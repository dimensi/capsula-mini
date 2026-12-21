package panel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"golang.org/x/sys/unix"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Shairport Sync 5.5.1 and 5.8.2, metadata/pipe.c. The first pvol field is
// the sender position; the second is attenuation already applied to the PCM.
type airEvent struct {
	code string
	pct  int
}

func parseAir(b []byte) (airEvent, bool) {
	if len(b) < 8 || len(b) > 192 || string(b[:4]) != "ssnc" {
		return airEvent{}, false
	}
	ev := airEvent{code: string(b[4:8])}
	switch ev.code {
	case "styp":
		switch t := string(b[8:]); t {
		case "Classic", "Realtime", "Buffered":
			return airEvent{code: t}, true
		}
	case "pbeg", "prsm", "pres", "paus", "pend", "aend":
		return ev, len(b) == 8
	case "pvol":
		values := strings.Split(string(b[8:]), ",")
		if len(values) != 4 {
			return ev, false
		}
		for i, v := range values {
			n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return ev, false
			}
			if i != 0 {
				continue
			}
			switch {
			case n == -144:
				ev.pct = -1
			case n >= -30 && n <= 0:
				ev.pct = int(math.Round((30 + n) * 100 / 30))
			default:
				return ev, false
			}
		}
		return ev, true
	}
	return ev, false
}
func (m *Controller) endAir() {
	m.air = ""
	m.state.Levels["airplay"] = nil
	m.remote = false
	m.stream = ""
	m.sender = ""
	m.pendingAir = nil
}
func (m *Controller) metadata(e airEvent, now time.Time) {
	if e.code == "aend" {
		// End of activity also happens during PAUSE. Only pend ends a stream.
		return
	}
	if e.code != "pvol" {
		m.lastAir = now
	}
	switch e.code {
	case "Realtime", "Buffered", "Classic":
		m.stream = e.code
	case "pend":
		m.endAir()
	case "paus":
		m.air = "paused"
	case "pbeg", "prsm", "pres":
		m.sender = ""
		m.air = "playing"
	case "pvol":
		if m.air == "" && m.sender != "Stopped" {
			m.air = "playing"
		}
		level := max(0, e.pct)
		m.state.Levels["airplay"] = point(level)
		if m.pendingAir != nil && (level == *m.pendingAir || now.After(m.pendingUntil)) {
			m.pendingAir = nil
		}
		m.hw.Display("airplay", e.pct)
	}
	m.update()
}

// Each XML item may span multiple lines and writes. Bound memory even if the
// sender emits artwork. A new item resynchronizes a truncated previous record.
func scanAir(ctx context.Context, r io.Reader, out chan<- airEvent) {
	reader := bufio.NewReaderSize(r, 1024)
	var item []byte
	for {
		line, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			item = nil
			continue
		}
		if i := bytes.LastIndex(line, []byte("<item>")); i >= 0 {
			line = line[i:]
			item = []byte{}
		}
		if item != nil {
			if len(item)+len(line) > 1024 {
				item = nil
			} else {
				item = append(item, line...)
				if bytes.HasSuffix(bytes.TrimSpace(line), []byte("</item>")) {
					if e, ok := decodeItem(item); ok {
						select {
						case out <- e:
						case <-ctx.Done():
							return
						}
					}
					item = nil
				}
			}
		}
		if err != nil {
			return
		}
	}
}
func decodeItem(data []byte) (airEvent, bool) {
	var x struct {
		XMLName xml.Name `xml:"item"`
		Type    string   `xml:"type"`
		Code    string   `xml:"code"`
		Length  int      `xml:"length"`
		Body    struct {
			Encoding string `xml:"encoding,attr"`
			Text     string `xml:",chardata"`
		} `xml:"data"`
	}
	if xml.Unmarshal(data, &x) != nil || x.Type != "73736e63" || len(x.Code) != 8 || x.Length > 184 {
		return airEvent{}, false
	}
	code, err := hex.DecodeString(x.Code)
	if err != nil {
		return airEvent{}, false
	}
	if x.Length != 0 && x.Body.Encoding != "base64" {
		return airEvent{}, false
	}
	payload, err := base64.StdEncoding.DecodeString(strings.TrimSpace(x.Body.Text))
	if err != nil || len(payload) != x.Length {
		return airEvent{}, false
	}
	return parseAir(append(append([]byte("ssnc"), code...), payload...))
}
func readAir(ctx context.Context, path string, out chan<- airEvent) {
	for ctx.Err() == nil {
		// Keep a writer reference too. Shairport opens its write end with
		// O_NONBLOCK; closing the reader on initial EOF can lose the first event.
		f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if err == nil {
			if fi, e := f.Stat(); e == nil && fi.Mode()&os.ModeNamedPipe != 0 {
				scanAir(ctx, pipeReader{ctx, int(f.Fd())}, out)
			}
			f.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Darwin kqueue and Linux epoll differ for nonblocking FIFOs. Keep a
// single descriptor owner and a bounded shutdown time on both systems.
type pipeReader struct {
	ctx context.Context
	fd  int
}

func (p pipeReader) Read(buf []byte) (int, error) {
	fds := []unix.PollFd{{Fd: int32(p.fd), Events: unix.POLLIN}}
	for p.ctx.Err() == nil {
		n, err := unix.Poll(fds, 250)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			return 0, io.EOF
		}
		n, err = unix.Read(p.fd, buf)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
	return 0, p.ctx.Err()
}

// RemoteControl.PlayerState follows pbeg/paus/pres/pend. The sender's
// AdvancedRemoteControl.PlaybackStatus may survive teardown in Shairport
// 5.8.2. Only apply changes within the current Realtime session.
func (m *Controller) observeAir(o Observation, now time.Time) {
	previous := m.lastSender
	if o.AirSender != "" {
		m.lastSender = o.AirSender
	}
	switch o.AirPlayer {
	case "Stopped":
		m.endAir()
		return
	case "Playing", "Paused":
		if o.AirStream == "Realtime" || o.AirStream == "Buffered" || o.AirStream == "Classic" {
			if m.stream != o.AirStream {
				m.sender = ""
			}
			m.stream = o.AirStream
		}
		if o.AirPlayer == "Paused" {
			m.air = "paused"
			m.sender = ""
			return
		}
		if m.stream == "Realtime" && o.AirSender != previous && o.AirSender != "" {
			m.sender = o.AirSender
		}
		switch m.sender {
		case "Paused":
			m.air = "paused"
		case "Stopped":
			m.air = ""
		default:
			m.air = "playing"
		}
		return
	}
	// Without a reliable receiver report, silence alone cannot end a pause.
	if now.Sub(m.lastAir) > 4*time.Second && o.Bus >= 0 && m.air != "paused" && m.sender != "Stopped" {
		if o.Air && m.air == "" {
			m.air = "playing"
		}
		if !o.Air && m.air != "" {
			m.endAir()
		}
	}
}
