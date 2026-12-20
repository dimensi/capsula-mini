package panel

import "time"

// Delay music taps only. A privacy, voice or timer action never waits here.
type taps struct {
	source, playback string
	count            int
	deadline         <-chan time.Time
}

func (t *taps) press(m *Controller, key uint16) []Command {
	if key != 148 || m.alarm || m.phase != "idle" || m.state.Source == "none" {
		*t = taps{}
		return m.key(key)
	}
	if t.source != m.state.Source || t.playback != m.state.Playback {
		*t = taps{source: m.state.Source, playback: m.state.Playback}
	}
	t.count++
	if t.count == 3 {
		t.fire(m)
	} else {
		t.deadline = time.After(310 * time.Millisecond)
	}
	return nil
}
func (t *taps) fire(m *Controller) {
	defer func() { *t = taps{} }()
	if m.alarm || m.phase != "idle" || t.source != m.state.Source || t.playback != m.state.Playback {
		return
	}
	if t.count == 1 {
		m.key(148)
		return
	}
	if t.source == "mpd" || t.source == "bluetooth" && m.btState != "" || t.source == "airplay" && m.transportAvailable() {
		op := "next"
		if t.count == 3 {
			op = "previous"
		}
		_ = m.hw.Transport(t.source, op, 0)
	}
}

// A lost key-up must never drive the level to the ceiling. Stop after five
// extra steps and whenever the audio role or source changes.
type repeatKey struct {
	key          uint16
	source, role string
	left         int
	deadline     <-chan time.Time
}

func (h *repeatKey) input(m *Controller, k uint16) bool {
	if k&0x8000 != 0 {
		if k&0x7fff == h.key {
			*h = repeatKey{}
		}
		return false
	}
	*h = repeatKey{}
	if k == 114 || k == 115 {
		*h = repeatKey{k, m.state.Source, m.state.VolumeTarget, 5, time.After(550 * time.Millisecond)}
	}
	return true
}
func (h *repeatKey) repeat(m *Controller) {
	h.deadline = nil
	if h.left == 0 || m.state.Source != h.source || m.state.VolumeTarget != h.role {
		h.left = 0
		return
	}
	m.key(h.key)
	h.left--
	if h.left > 0 {
		h.deadline = time.After(200 * time.Millisecond)
	}
}

// The wire and mixer stay in percent. Never show zero for a non-zero level.
func DisplayLevel(role string, percent int) int {
	if role == "airplay" || percent <= 0 {
		return percent
	}
	return min(10, max(1, (percent+5)/10))
}
func keyLevel(role string, percent int, up bool) int {
	delta := 1
	if !up {
		delta = -1
	}
	if role == "airplay" {
		return min(100, max(0, percent+delta*5))
	}
	return min(100, max(0, 10*(DisplayLevel(role, percent)+delta)))
}
