package panel

import (
	"reflect"
	"testing"
	"time"
)

func TestContextKeys(t *testing.T) {
	m, h := initial()
	m.mpd = "play"
	m.update()
	var g taps
	for n := 1; n <= 3; n++ {
		for i := 0; i < n; i++ {
			g.press(m, 148)
		}
		if n < 3 {
			g.fire(m)
		}
	}
	g.press(m, 148)
	m.alarm = true
	if c := g.press(m, 148); len(c) != 1 || c[0].Command != "cancel" || g.deadline != nil {
		t.Fatal(c, g)
	}
	m.alarm = false
	g.press(m, 148)
	m.metadata(airEvent{"pvol", 40}, time.Now())
	g.fire(m)
	if !reflect.DeepEqual(h.ops, []string{"mpd:pause:0", "mpd:next:0", "mpd:previous:0", "display:airplay:40"}) {
		t.Fatal(h.ops)
	}
}
func TestAirPlayProfiles(t *testing.T) {
	for _, stream := range []string{"Classic", "Buffered", "Realtime"} {
		m, h := initial()
		m.mpd = "play"
		e, ok := decodeItem([]byte(item("styp", stream)))
		if !ok {
			t.Fatal(stream)
		}
		m.metadata(e, time.Now())
		m.metadata(airEvent{"pvol", 40}, time.Now())
		m.key(115)
		m.key(115)
		if *m.state.Levels["airplay"] != 40 {
			t.Fatal("optimistic level")
		}
		m.metadata(airEvent{"pvol", 50}, time.Now())
		m.key(148)
		want := []string{"display:airplay:40", "airplay:volume:45", "airplay:volume:50", "display:airplay:50"}
		if stream != "Classic" {
			want = append(want, "airplay:pause:0")
		}
		if !reflect.DeepEqual(h.ops, want) {
			t.Fatal(stream, h.ops)
		}
		m.metadata(airEvent{"pvol", -1}, time.Now())
		m.key(115)
		if h.ops[len(h.ops)-1] != "airplay:volume:5" {
			t.Fatal(h.ops)
		}
		m.metadata(airEvent{"pend", 0}, time.Now())
		if m.stream != "" || m.pendingAir != nil || m.state.Source != "mpd" {
			t.Fatal(m.state)
		}
	}
}
func TestHold(t *testing.T) {
	m, _ := initial()
	var h repeatKey
	h.input(m, 115)
	for i := 0; i < 8; i++ {
		h.repeat(m)
	}
	if *m.state.Levels["master"] != 90 || h.deadline != nil {
		t.Fatal(m.state)
	}
	h.input(m, 114)
	if h.input(m, 114|0x8000) || h.deadline != nil {
		t.Fatal("release")
	}
	h.input(m, 114)
	m.phase = "speaking"
	m.update()
	h.repeat(m)
	if *m.state.Levels["tts"] != 40 || h.deadline != nil {
		t.Fatal(m.state)
	}
}

func TestVolumeScales(t *testing.T) {
	for _, role := range []string{"master", "tts", "alarm", "airplay"} {
		for v := 0; v <= 100; v++ {
			down, up := keyLevel(role, v, false), keyLevel(role, v, true)
			if down < 0 || down > v || up < v || up > 100 {
				t.Fatalf("%s %d -> %d,%d", role, v, down, up)
			}
			if role == "airplay" {
				if DisplayLevel(role, v) != v || up != min(100, v+5) || down != max(0, v-5) {
					t.Fatal(role, v)
				}
			} else if DisplayLevel(role, v) > 10 || up%10 != 0 || down%10 != 0 || v > 0 && DisplayLevel(role, v) == 0 {
				t.Fatal(role, v)
			}
		}
	}
	if DisplayLevel("master", 57) != 6 || keyLevel("master", 57, false) != 50 || keyLevel("master", 57, true) != 70 {
		t.Fatal("transition")
	}
}

// Releasing the phone while a key is held must not transfer the remaining
// presses to master. A late volume notification must not rewrite other gains.
func TestEndStreamWhileHolding(t *testing.T) {
	m, h := initial()
	m.state.Levels["master"] = point(57)
	m.metadata(airEvent{"Buffered", 0}, time.Now())
	m.metadata(airEvent{"pvol", 25}, time.Now())
	var hold repeatKey
	if hold.input(m, 114) {
		m.key(114)
	}
	m.metadata(airEvent{"pvol", 20}, time.Now())
	m.metadata(airEvent{"pend", 0}, time.Now())
	for i := 0; i < 6; i++ {
		hold.repeat(m)
	}
	if *m.state.Levels["master"] != 57 || m.state.VolumeTarget != "master" || m.pendingAir != nil || hold.deadline != nil {
		t.Fatal(m.state)
	}
	if !reflect.DeepEqual(h.ops, []string{"display:airplay:25", "airplay:volume:20", "display:airplay:20"}) {
		t.Fatal(h.ops)
	}
}

func TestAlarmThenVoiceThenMusic(t *testing.T) {
	m, _ := initial()
	m.metadata(airEvent{"Realtime", 0}, time.Now())
	m.metadata(airEvent{"pvol", 35}, time.Now())
	m.phase, m.alarm = "speaking", true
	m.update()
	m.key(115)
	m.alarm = false
	m.update()
	m.key(114)
	m.phase = "idle"
	m.update()
	m.key(115)
	if m.pendingAir == nil || *m.pendingAir != 40 {
		t.Fatal(m.pendingAir)
	}
	m.metadata(airEvent{"pvol", 40}, time.Now())
	for name, level := range map[string]int{"master": 35, "alarm": 60, "tts": 30, "airplay": 40} {
		if v := m.state.Levels[name]; v == nil || *v != level {
			t.Fatal(name, v)
		}
	}
}
