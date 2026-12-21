package clock

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func weatherClock(t *testing.T) *Clock {
	t.Helper()
	d := t.TempDir()
	c := &Clock{message: filepath.Join(d, "message"), colonTop: filepath.Join(d, "top"), colonBot: filepath.Join(d, "bottom"), bright: 128, cmdCh: make(chan clockCmd)}
	for _, p := range []string{c.message, c.colonTop, c.colonBot} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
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
	}{{-60, "-60C"}, {-8, " -8C"}, {0, "  0C"}, {7, "  7C"}, {60, " 60C"}} {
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
