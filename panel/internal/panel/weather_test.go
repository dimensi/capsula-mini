package panel

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestWeatherRequest(t *testing.T) {
	m, h := initial()
	send := func(id string, rev int, target, value, want string) {
		t.Helper()
		payload := fmt.Sprintf(`{"event":"panel_request","data":{"session":"A","rev":%d,"id":"%s","op":"show_temperature","target":"%s","value":%s}}`, rev, id, target, value)
		before := m.Snapshot()
		out, err := m.receive([]byte(payload))
		if err != nil || len(out) != 2 || out[0].Command != "panel_result" || out[0].Data.(Result).Status != want || !reflect.DeepEqual(before, out[1]) {
			t.Fatal(payload, out, err)
		}
	}
	send("blocked", 1, "outdoor", "-5", "unavailable")
	m.key(248)
	send("a", 1, "outdoor", "-60", "ok")
	send("a", 1, "outdoor", "-60", "ok")
	send("b", 1, "outdoor", "60", "ok")
	send("c", 1, "outdoor", "0", "ok")
	send("d", 1, "outdoor", "61", "invalid")
	send("e", 1, "outdoor", "-61", "invalid")
	send("f", 1, "outdoor", "null", "invalid")
	send("g", 1, "indoor", "10", "invalid")
	send("h", 2, "outdoor", "10", "stale")
	if !reflect.DeepEqual(h.ops, []string{"temperature:-60", "temperature:60", "temperature:0"}) {
		t.Fatal(h.ops)
	}
	h.fail = true
	send("failed", 1, "outdoor", "30", "unavailable")
}

func TestRealtimeTransportConfirmation(t *testing.T) {
	m, h := initial()
	now := time.Now()
	o := h.Inspect()
	o.AirStream = "Realtime"
	o.AirPlayer = "Playing"
	o.AirSender = "Playing"
	o.Air = true
	m.observe(o, now)
	request := func(id, op, want string) {
		t.Helper()
		in := fmt.Sprintf(`{"event":"panel_request","data":{"session":"A","rev":%d,"id":"%s","op":"%s","target":"airplay"}}`, m.state.Rev, id, op)
		out, err := m.receive([]byte(in))
		if err != nil || out[0].Data.(Result).Status != "ok" || out[1].Data.(State).Playback != want {
			t.Fatal(out, err)
		}
	}
	request("p", "pause", "playing")
	o.AirSender = "Paused"
	m.observe(o, now)
	m.metadata(airEvent{"aend", 0}, now)
	for _, active := range []bool{true, false, true} {
		o.Air = active
		m.observe(o, now.Add(time.Minute))
		if m.state.Source != "airplay" || m.state.Playback != "paused" {
			t.Fatal(m.state)
		}
	}
	request("r", "resume", "paused")
	o.AirSender = "Playing"
	m.observe(o, now)
	request("s", "stop", "playing")
	o.AirSender = "Stopped"
	m.observe(o, now)
	m.observe(o, now.Add(time.Minute))
	if m.state.Source != "none" || m.state.Playback != "idle" || !reflect.DeepEqual(h.ops, []string{"airplay:pause:0", "airplay:resume:0", "airplay:stop:0"}) {
		t.Fatal(m.state, h.ops)
	}
	m.metadata(airEvent{"pend", 0}, now)
	m.metadata(airEvent{"Realtime", 0}, now)
	m.metadata(airEvent{"pbeg", 0}, now)
	m.observe(o, now)
	if m.state.Playback != "playing" {
		t.Fatal("stale sender status", m.state)
	}
}
func TestReceiverPauseSurvivesSilence(t *testing.T) {
	m, h := initial()
	now := time.Now()
	for _, code := range []string{"Buffered", "pbeg", "paus", "aend"} {
		m.metadata(airEvent{code, 0}, now)
	}
	o := h.Inspect()
	m.observe(o, now.Add(30*time.Second))
	if m.state.Playback != "paused" {
		t.Fatal(m.state)
	}
	o.AirPlayer = "Paused"
	m.observe(o, now.Add(time.Minute))
	if m.state.Playback != "paused" {
		t.Fatal(m.state)
	}
	o.AirPlayer = "Playing"
	m.observe(o, now.Add(time.Minute))
	if m.state.Playback != "playing" {
		t.Fatal(m.state)
	}
	o.AirPlayer = "Stopped"
	m.observe(o, now.Add(time.Minute))
	if m.state.Source != "none" {
		t.Fatal(m.state)
	}
}
