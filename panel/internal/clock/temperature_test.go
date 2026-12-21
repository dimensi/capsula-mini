package clock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func weatherClock(t *testing.T) *Clock {
	t.Helper()
	d := t.TempDir()
	c := &Clock{mapSeg: filepath.Join(d, "map_seg7"), message: filepath.Join(d, "message"), colonTop: filepath.Join(d, "top"), colonBot: filepath.Join(d, "bottom"), bright: 128, cmdCh: make(chan clockCmd)}
	for _, p := range []string{c.message, c.colonTop, c.colonBot} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw := make([]byte, 128)
	raw['C'] = 0x39
	raw['-'] = 0x40
	raw['0'] = 0x3f
	if err := os.WriteFile(c.mapSeg, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return c
}
func TestTemperatureOverlay(t *testing.T) {
	c := weatherClock(t)
	field := func(want string) {
		t.Helper()
		b, err := os.ReadFile(c.message)
		if err != nil || string(b) != want {
			t.Fatalf("%q != %q: %v", b, want, err)
		}
	}
	for _, v := range []struct {
		n    int
		text string
	}{{-60, "-60^"}, {-8, " -8^"}, {0, "  0^"}, {7, "  7^"}, {60, " 60^"}} {
		now := time.Now()
		c.exec(clockCmd{kind: cmdTemperature, val: v.n})
		if dt := c.tempUntil.Sub(now); dt < 6*time.Second || dt > 7*time.Second {
			t.Fatal(dt)
		}
		c.exec(clockCmd{kind: cmdPlayFaces, faces: []string{"idle"}})
		c.render(c.tempUntil.Add(-time.Millisecond))
		field(v.text)
		c.render(c.tempUntil)
		field(c.tempUntil.Format("1504"))
	}
	raw, err := os.ReadFile(c.mapSeg)
	if err != nil || len(raw) != 128 || raw['^'] != 0x63 || raw['C'] != 0x39 || raw['-'] != 0x40 || raw['0'] != 0x3f || raw['a'] != 0x23 {
		t.Fatal("unexpected segment map", err, raw)
	}
	c.exec(clockCmd{kind: cmdTemperature, val: 21})
	c.exec(clockCmd{kind: cmdClearTemperature})
	now := time.Now()
	c.render(now)
	field(now.Format("1504"))
	c.exec(clockCmd{kind: cmdTemperature, val: -12})
	c.exec(clockCmd{kind: cmdShowVolume, pct: 65, air: true})
	c.exec(clockCmd{kind: cmdTemperature, val: 5})
	c.render(time.Now())
	field("A 65")
	c.render(c.volUntil)
	field(c.volUntil.Format("1504"))
}
func TestTemperatureAcknowledgement(t *testing.T) {
	for _, valid := range []bool{true, false} {
		c := weatherClock(t)
		if !valid {
			c.message = t.TempDir()
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); c.Serve(ctx) }()
		ok := c.ShowTemperature(-3)
		c.ShowVolume(8)
		blocked := c.ShowTemperature(20)
		cancel()
		<-done
		if ok != valid || blocked {
			t.Fatal(valid, ok, blocked)
		}
	}
}

func TestDegreeInEveryTemperature(t *testing.T) {
	c := weatherClock(t)
	if err := c.registerGlyphs(); err != nil {
		t.Fatal(err)
	}
	for n := -60; n <= 60; n++ {
		c.exec(clockCmd{kind: cmdTemperature, val: n})
		c.render(time.Now())
		got, err := os.ReadFile(c.message)
		if err != nil || len(got) != 4 || c.segMap[got[3]] != 0x63 || string(got[:3]) != fmt.Sprintf("%3d", n) {
			t.Fatal(n, string(got), err)
		}
	}
}
func TestDegreeMapFailure(t *testing.T) {
	c := weatherClock(t)
	if err := os.WriteFile(c.mapSeg, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	c.exec(clockCmd{kind: cmdTemperature, val: 2})
	c.render(time.Now())
	if c.mode != modeTime || c.tempDrawn || c.segHave {
		t.Fatal("falsely acknowledged malformed map")
	}
}
