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

// Shairport Sync 5.5.1, metadata/pipe.c. The first pvol field is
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
}
func (m *Controller) metadata(e airEvent, now time.Time) {
	m.lastAir = now
	switch e.code {
	case "pend", "aend":
		m.endAir()
	case "paus":
		m.air = "paused"
	case "pbeg", "prsm", "pres":
		m.air = "playing"
	case "pvol":
		if m.air == "" {
			m.air = "playing"
		}
		if e.pct < 0 {
			m.state.Levels["airplay"] = nil
		} else {
			m.state.Levels["airplay"] = point(e.pct)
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
