package panel

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type State struct {
	V            int             `json:"v"`
	Mock         bool            `json:"mock"`
	Session      string          `json:"session"`
	Rev          int             `json:"rev"`
	Mic          string          `json:"mic"`
	Source       string          `json:"source"`
	Playback     string          `json:"playback"`
	Levels       map[string]*int `json:"levels"`
	Controls     []string        `json:"controls"`
	VolumeTarget string          `json:"volume_target"`
	Ducked       bool            `json:"ducked"`
}
type Command struct {
	Command string `json:"command"`
	Data    any    `json:"data"`
}
type Result struct {
	Session string `json:"session"`
	ID      string `json:"id"`
	Status  string `json:"status"`
	Rev     int    `json:"rev"`
}
type event struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}
type voice struct {
	Session string `json:"session"`
	Phase   string `json:"phase"`
	Alarm   *bool  `json:"alarm"`
	HA      *bool  `json:"ha"`
}
type request struct {
	Session string `json:"session"`
	ID      string `json:"id"`
	Rev     uint64 `json:"rev"`
	Op      string `json:"op"`
	Target  string `json:"target,omitempty"`
	Value   *int   `json:"value,omitempty"`
}

func point(n int) *int { return &n }
func (m *Controller) Snapshot() Command {
	s := m.state
	levels := map[string]*int{}
	for k, v := range s.Levels {
		if v != nil {
			levels[k] = point(*v)
		} else {
			levels[k] = nil
		}
	}
	s.Levels = levels
	s.Controls = slices.Clone(s.Controls)
	return Command{"panel_state", s}
}

// Reject alternate case and duplicate keys before encoding/json merges them.
// Each envelope and its data object are passed through this check separately.
func uniqueKeys(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool)
	for d.More() {
		k, err := d.Token()
		key, ok := k.(string)
		if err != nil || !ok || key != strings.ToLower(key) || seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return false
		}
	}
	return true
}
func strict(raw []byte, v any) error {
	if !uniqueKeys(raw) {
		return ErrProtocol
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("trailing input")
	}
	return nil
}

var validID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
var ErrProtocol = errors.New("invalid WS v1 frame")

// All mutations, including the physical keys and the DLNA callbacks, run on one loop.
type Hardware interface {
	Inspect() Observation
	Level(string, int) error
	Duck(bool) error
	Gate(bool) bool // true requests a closed microphone; returns verification
	Transport(string, string, int) error
	Display(string, int)
	Temperature(int) bool
	Scene(string, bool)
}
type Observation struct {
	BTState                         string
	Levels                          map[string]*int
	Mic                             string
	Bus                             int // -1 if unavailable
	Air, Bluetooth                  bool
	Remote                          bool
	AirStream, AirPlayer, AirSender string
}
type Controller struct {
	btState            string
	hw                 Hardware
	state              State
	phase              string
	alarm              bool
	mpd, air           string
	lastAir            time.Time
	stream             string
	lastSender, sender string
	pendingAir         *int
	pendingUntil       time.Time
	bluetooth, remote  bool
	seen               map[string]Result
	requestedMute      bool
	bus                int
	lastScene          string
}

func New(hw Hardware) *Controller {
	m := &Controller{hw: hw, phase: "idle", requestedMute: true, bus: -1}
	m.state = State{
		V: 1, Rev: 1, Mic: "unavailable", Source: "none", Playback: "idle",
		Levels:   map[string]*int{"master": nil, "tts": nil, "alarm": nil, "airplay": nil},
		Controls: []string{}, VolumeTarget: "master",
	}
	return m
}
func (m *Controller) connect(session string) Command {
	m.seen = make(map[string]Result)
	m.state.Session = session
	m.state.Rev = 1
	return m.Snapshot()
}
func (m *Controller) disconnect() {
	m.phase = "idle"
	m.alarm = false
	m.state.Session = ""
	m.seen = nil
	m.update()
}
func (m *Controller) update() {
	s := &m.state
	s.Source, s.Playback = "none", "idle"
	switch {
	case m.air == "playing":
		s.Source, s.Playback = "airplay", m.air
	case m.btState == "playing" || (m.bluetooth && m.btState == ""):
		s.Source, s.Playback = "bluetooth", "playing"
	case m.mpd == "play":
		s.Source, s.Playback = "mpd", "playing"
	case m.air == "paused":
		s.Source, s.Playback = "airplay", m.air
	case m.btState == "paused":
		s.Source, s.Playback = "bluetooth", "paused"
	case m.mpd == "pause":
		s.Source, s.Playback = "mpd", "paused"
	}
	s.VolumeTarget = "master"
	switch {
	case m.alarm:
		s.VolumeTarget = "alarm"
	case m.phase == "speaking":
		s.VolumeTarget = "tts"
	case s.Source == "airplay":
		s.VolumeTarget = "airplay"
	}
	s.Controls = []string{}
	if (s.Source == "bluetooth" && m.btState != "") || s.Source == "mpd" || (s.Source == "airplay" && m.transportAvailable()) {
		if s.Playback == "playing" {
			s.Controls = append(s.Controls, "pause")
		} else {
			s.Controls = append(s.Controls, "resume")
		}
		s.Controls = append(s.Controls, "stop", "volume")
	} else if s.Source == "bluetooth" || (s.Source == "airplay" && m.stream == "Classic") {
		s.Controls = append(s.Controls, "volume")
	}
	want := 100
	if s.Playback == "playing" && (m.alarm || slices.Contains([]string{"listening", "thinking", "speaking", "followup"}, m.phase)) {
		want = 50
	}
	if m.bus >= 0 && m.bus != want {
		if err := m.hw.Duck(want == 50); err == nil {
			m.bus = want
		} else {
			log.Printf("music bus: %v", err)
		}
	}
	s.Ducked = m.bus == 50
	scene := m.phase
	if scene == "followup" {
		scene = "listening"
	}
	if m.alarm {
		scene = "alarm"
	}
	key := scene + "/" + s.Mic
	if key != m.lastScene {
		m.hw.Scene(scene, s.Mic != "ready")
		m.lastScene = key
	}
}
func (m *Controller) gate(off bool) string {
	m.requestedMute = true
	m.state.Mic = "unavailable"
	if off {
		m.phase = "idle"
	}
	if !m.hw.Gate(off) {
		if !off {
			m.hw.Gate(true)
		}
		return "error"
	}
	if off {
		m.state.Mic = "muted"
	} else {
		m.state.Mic = "ready"
		m.requestedMute = false
	}
	return "ok"
}
func (m *Controller) observe(o Observation, now time.Time) {
	for _, role := range []string{"master", "tts", "alarm"} {
		m.state.Levels[role] = o.Levels[role]
	}
	m.bus = o.Bus
	m.bluetooth = o.Bluetooth
	m.btState = o.BTState
	m.remote = o.Remote
	switch {
	case o.Mic == "ready" && !m.requestedMute:
		m.state.Mic = "ready"
	case o.Mic == "muted":
		m.state.Mic = "muted"
		m.requestedMute = true
	case o.Mic == "unavailable" || o.Mic == "":
		m.state.Mic = "unavailable"
		m.requestedMute = true
	default:
		m.gate(true)
	}
	if m.state.Mic != "ready" && m.phase != "speaking" {
		m.phase = "idle"
	}
	m.observeAir(o, now)
	m.update()
}
func (m *Controller) change(r request) string {
	s := &m.state
	if r.Op != "set_level" && r.Op != "show_temperature" && r.Value != nil {
		return "invalid"
	}
	switch r.Op {
	case "show_temperature":
		if r.Target != "outdoor" || r.Value == nil || *r.Value < -60 || *r.Value > 60 {
			return "invalid"
		}
		if s.Mic != "ready" || !m.hw.Temperature(*r.Value) {
			return "unavailable"
		}
	case "mic_off":
		if r.Target != "" {
			return "invalid"
		}
		return m.gate(true)
	case "set_level":
		if _, ok := s.Levels[r.Target]; !ok || r.Value == nil || *r.Value < 0 || *r.Value > 100 {
			return "invalid"
		}
		if r.Target == "airplay" {
			if s.Source != "airplay" {
				return "unavailable"
			}
			if !slices.Contains(s.Controls, "volume") {
				return "unsupported"
			}
			// A pvol confirms the actual player gain. Rapid taps may precede it.
			if m.hw.Transport("airplay", "volume", *r.Value) != nil {
				return "error"
			}
			m.pendingAir = point(*r.Value)
			m.pendingUntil = time.Now().Add(550 * time.Millisecond)
			return "ok"
		}
		if s.Levels[r.Target] == nil {
			return "unavailable"
		}
		if m.hw.Level(r.Target, *r.Value) != nil {
			return "error"
		}
		s.Levels[r.Target] = point(*r.Value)
		m.hw.Display(r.Target, *r.Value)
	case "stop", "resume", "pause":
		if !slices.Contains([]string{"mpd", "bluetooth", "airplay"}, r.Target) {
			return "invalid"
		}
		if r.Target != s.Source {
			return "unavailable"
		}
		if !slices.Contains(s.Controls, r.Op) {
			return "unsupported"
		}
		if m.hw.Transport(r.Target, r.Op, 0) != nil {
			return "error"
		}
	default:
		return "unsupported"
	}
	return "ok"
}

// In Shairport 5.8.2 RemoteControl.Available reports DACP only.
// AP2 sends controls on its event channel. The classic receiver patch
// applies local volume even if DACP is absent, never transport commands.
func (m *Controller) transportAvailable() bool {
	return m.remote || m.stream == "Realtime" || m.stream == "Buffered"
}

func (m *Controller) key(code uint16) []Command {
	s := &m.state
	cmd := func(name, target string) []Command {
		if s.Session == "" {
			return nil
		}
		data := map[string]string{"session": s.Session}
		if target != "" {
			data["target"] = target
		}
		return []Command{{name, data}}
	}
	switch code {
	case 248:
		// Never turn a missing or partly muted source into an open microphone.
		if s.Mic == "unavailable" {
			m.gate(true)
		} else {
			m.gate(s.Mic == "ready")
		}
	case 582:
		if m.alarm {
			return cmd("cancel", "alarm")
		}
		if s.Mic == "ready" {
			return cmd("start_listening", "")
		}
	case 148:
		if m.alarm {
			return cmd("cancel", "alarm")
		}
		if m.phase != "idle" && m.phase != "error" {
			return cmd("cancel", "voice")
		}
		op := "pause"
		if s.Playback == "paused" {
			op = "resume"
		}
		if s.Source != "none" {
			m.change(request{Op: op, Target: s.Source})
		}
	case 114, 115:
		role := s.VolumeTarget
		if v := s.Levels[role]; v != nil {
			if role == "airplay" && m.pendingAir != nil && time.Now().Before(m.pendingUntil) {
				v = m.pendingAir
			}
			target := keyLevel(role, *v, code == 115)
			status := m.change(request{Op: "set_level", Target: role, Value: &target})
			if status == "unsupported" || status == "error" {
				m.hw.Display(role, *v)
			}
		}
	}
	m.update()
	return nil
}
func (m *Controller) changed(before State) bool {
	if reflect.DeepEqual(before, m.state) {
		return false
	}
	m.state.Rev++
	return true
}
func (m *Controller) receive(raw []byte) ([]Command, error) {
	var e event
	if strict(raw, &e) != nil || m.state.Session == "" {
		return nil, ErrProtocol
	}
	before := m.Snapshot().Data.(State)
	switch e.Event {
	case "voice_state":
		var v voice
		if strict(e.Data, &v) != nil || v.Session != m.state.Session || v.Alarm == nil || v.HA == nil || !slices.Contains([]string{"idle", "listening", "thinking", "speaking", "followup", "error"}, v.Phase) {
			return nil, ErrProtocol
		}
		if m.state.Mic != "ready" && slices.Contains([]string{"listening", "thinking", "followup"}, v.Phase) {
			return []Command{m.Snapshot()}, nil
		}
		m.phase = v.Phase
		m.alarm = *v.Alarm
		m.update()
		if m.changed(before) {
			return []Command{m.Snapshot()}, nil
		}
		return nil, nil
	case "panel_request":
		var r request
		if strict(e.Data, &r) != nil || !validID.MatchString(r.ID) || r.Session == "" || r.Rev == 0 {
			return nil, ErrProtocol
		}
		result := Result{m.state.Session, r.ID, "stale", m.state.Rev}
		if r.Session == m.state.Session {
			if old, found := m.seen[r.ID]; found {
				return []Command{{"panel_result", old}, m.Snapshot()}, nil
			}
			if len(m.seen) >= 4096 {
				return nil, ErrProtocol
			}
			if r.Rev == uint64(m.state.Rev) {
				result.Status = m.change(r)
				m.update()
				m.changed(before)
				result.Rev = m.state.Rev
			}
			m.seen[r.ID] = result
		}
		return []Command{{"panel_result", result}, m.Snapshot()}, nil
	default:
		return nil, ErrProtocol
	}
}
