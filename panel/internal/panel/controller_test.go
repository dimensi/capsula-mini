package panel

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fake struct {
	ops    []string
	closed bool
	fail   bool
}

func (h *fake) Level(role string, v int) error {
	h.ops = append(h.ops, fmt.Sprintf("%s:%d", role, v))
	if h.fail {
		return ErrProtocol
	}
	return nil
}
func (h *fake) Temperature(v int) bool {
	h.ops = append(h.ops, fmt.Sprintf("temperature:%d", v))
	return !h.fail
}
func (h *fake) Display(role string, v int) {
	h.ops = append(h.ops, fmt.Sprintf("display:%s:%d", role, v))
}
func (h *fake) Transport(src, op string, v int) error {
	h.ops = append(h.ops, fmt.Sprintf("%s:%s:%d", src, op, v))
	return nil
}
func (h *fake) Gate(off bool) bool { h.closed = off; return !h.fail }
func (h *fake) Duck(on bool) error { h.ops = append(h.ops, fmt.Sprintf("duck:%t", on)); return nil }
func (h *fake) Scene(string, bool) {}
func (h *fake) Inspect() Observation {
	return Observation{Levels: map[string]*int{"master": point(35), "tts": point(40), "alarm": point(50)}, Mic: "muted", Bus: 100}
}
func initial() (*Controller, *fake) {
	h := &fake{}
	m := New(h)
	m.observe(h.Inspect(), time.Now())
	m.connect("A")
	return m, h
}
func TestAgreedExchange(t *testing.T) {
	f, err := os.Open("testdata/exchange.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	var m *Controller
	n := 0
	for scan.Scan() {
		n++
		var step struct {
			New, Key string
			Up, Down json.RawMessage
		}
		if err := json.Unmarshal(scan.Bytes(), &step); err != nil {
			t.Fatal(err)
		}
		var replies []Command
		switch {
		case step.New != "":
			m, _ = initial()
			replies = []Command{m.connect(step.New)}
		case step.Key != "":
			before := m.Snapshot().Data.(State)
			switch step.Key {
			case "ready":
				m.key(248)
			case "airplay":
				m.metadata(airEvent{"pvol", 35}, time.Now())
			case "phone60":
				m.metadata(airEvent{"pvol", 60}, time.Now())
			case "start":
				replies = m.key(582)
			case "voice", "alarm":
				replies = m.key(148)
			default:
				t.Fatal(step.Key)
			}
			if m.changed(before) {
				replies = append(replies, m.Snapshot())
			}
		default:
			replies, err = m.receive(step.Up)
			if err != nil {
				t.Fatal(n, err)
			}
		}
		if replies == nil {
			replies = []Command{}
		}
		// Only the mock flag differs on the real server.
		b, _ := json.Marshal(replies)
		var got, want any
		json.Unmarshal(b, &got)
		json.Unmarshal([]byte(strings.ReplaceAll(string(step.Down), `"mock":true`, `"mock":false`)), &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("step %d: got %s want %s", n, b, step.Down)
		}
	}
	if n != 22 || scan.Err() != nil {
		t.Fatal(n, scan.Err())
	}
}
func TestButtonRouting(t *testing.T) {
	m, h := initial()
	m.key(115)
	m.mpd = "play"
	m.metadata(airEvent{"pvol", 50}, time.Now())
	m.key(114)
	m.key(148)
	m.remote = true
	m.update()
	m.key(115)
	m.key(148)
	if *m.state.Levels["airplay"] != 50 {
		t.Fatal("optimistic AirPlay write")
	}
	m.metadata(airEvent{"pvol", 55}, time.Now())
	m.phase = "speaking"
	m.update()
	m.key(115)
	m.alarm = true
	m.update()
	m.key(114)
	m.disconnect()
	want := []string{"master:50", "display:master:50", "display:airplay:50", "display:airplay:50", "airplay:volume:55", "airplay:pause:0", "display:airplay:55", "duck:true", "tts:50", "display:tts:50", "alarm:40", "display:alarm:40", "duck:false"}
	if !reflect.DeepEqual(h.ops, want) {
		t.Fatal(h.ops)
	}
	if *m.state.Levels["master"] != 50 || *m.state.Levels["airplay"] != 55 {
		t.Fatal(m.state)
	}
}
func TestPrivacyAndErrors(t *testing.T) {
	m, h := initial()
	h.fail = true
	m.key(248)
	if !h.closed || m.state.Mic == "ready" {
		t.Fatal("failed unmute")
	}
	h.fail = false
	m.key(248)
	m.key(248)
	if m.state.Mic != "ready" {
		t.Fatal(m.state)
	}
	o := h.Inspect()
	o.Mic = "unavailable"
	m.observe(o, time.Now())
	o.Mic = "ready"
	m.observe(o, time.Now())
	if m.state.Mic == "ready" || !h.closed {
		t.Fatal("reopened after device loss")
	}
	h.fail = true
	m.key(114)
	if *m.state.Levels["master"] != 35 {
		t.Fatal("failed level")
	}
	for _, bad := range []string{`{"event":"snapshot","data":{"volume":1}}`, `{"event":"voice_state","data":{"session":"A","phase":"idle","phase":"speaking","alarm":false,"ha":true}}`, `{"event":"panel_request","data":{"session":"A","rev":1,"op":"set_level","id":"a","target":"master","value":0.9}}`} {
		if _, err := m.receive([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
func TestWSLocal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &fake{}
	s := NewServer()
	air := make(chan airEvent, 2)
	done := make(chan struct{})
	go func() { defer close(done); s.loop(ctx, New(h), Feeds{}, air) }()
	defer func() { cancel(); <-done }()
	srv := httptest.NewServer(s.Handler(ctx))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/"
	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	read := func() State {
		var msg struct {
			Command string
			Data    State
		}
		if err := c.ReadJSON(&msg); err != nil || msg.Command != "panel_state" {
			t.Fatal(msg, err)
		}
		return msg.Data
	}
	if st := read(); st.Mock || st.Mic != "muted" || st.Session == "" {
		t.Fatal(st)
	}
	if c2, r, err := websocket.DefaultDialer.Dial(url, nil); err == nil || r == nil || r.StatusCode != 409 {
		if c2 != nil {
			c2.Close()
		}
		t.Fatal("second client")
	}
	air <- airEvent{"pvol", 85}
	if st := read(); st.Source != "airplay" || *st.Levels["airplay"] != 85 || *st.Levels["master"] != 35 {
		t.Fatal(st)
	}
}
