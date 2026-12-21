package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"marusia-d/internal/clock"
	"marusia-d/internal/mpdproxy"
	"marusia-d/internal/panel"
	"marusia-d/internal/ring"
	"marusia-d/internal/touch"
)

const (
	rawSource   = "alsa_input.micboost"
	cleanSource = "micboost_echo_cancel"
	musicBus    = "music_bus"
	remoteIF    = "org.gnome.ShairportSync.RemoteControl"
)

type board struct {
	fadeTo chan int
	btPath dbus.ObjectPath
	ctx    context.Context
	player *mpdLink
	lights *ring.Ring
	clock  *clock.Clock
	run    func(...string) ([]byte, error)
}

func paCommand(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "pactl", args...)
	c.Env = append(os.Environ(), "PULSE_SERVER=unix:/var/run/pulse/native", "LC_ALL=C")
	return c
}
func runPulse(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
	defer cancel()
	return paCommand(ctx, args...).Output()
}
func watchPulse(ctx context.Context, dirty chan<- struct{}) {
	for ctx.Err() == nil {
		c := paCommand(ctx, "subscribe")
		r, err := c.StdoutPipe()
		if err == nil && c.Start() == nil {
			scan := bufio.NewScanner(r)
			for scan.Scan() {
				line := scan.Text()
				if strings.Contains(line, " on source ") || strings.Contains(line, " on sink ") || strings.Contains(line, " on server ") {
					select {
					case dirty <- struct{}{}:
					default:
					}
				}
			}
			_ = c.Wait()
		}
		sleepCtx(ctx, 3*time.Second)
	}
}

// Only use explicitly named PulseAudio endpoints. Never use the system default.
type pulseNode struct {
	Name   string
	State  string
	Mute   *bool
	Volume map[string]struct{ Value int }
}

func (b *board) list(kind string) ([]pulseNode, error) {
	data, err := b.run("--format=json", "list", kind)
	if err != nil {
		return nil, err
	}
	var nodes []pulseNode
	err = json.Unmarshal(data, &nodes)
	return nodes, err
}
func micState(nodes []pulseNode) string {
	var a, c *bool
	for _, n := range nodes {
		switch n.Name {
		case rawSource:
			a = n.Mute
		case cleanSource:
			c = n.Mute
		}
	}
	if a == nil || c == nil {
		return "unavailable"
	}
	if *a != *c {
		return "partial"
	}
	if *a {
		return "muted"
	}
	return "ready"
}
func (b *board) Gate(off bool) bool {
	names := [2]string{cleanSource, rawSource}
	val, want := "1", "muted"
	if !off {
		nodes, err := b.list("sources")
		if err != nil || micState(nodes) != "muted" {
			return false
		}
		names = [2]string{rawSource, cleanSource}
		val, want = "0", "ready"
	}
	ok := true
	for _, name := range names {
		if _, err := b.run("set-source-mute", name, val); err != nil {
			ok = false
			if !off {
				break
			}
		}
	}
	nodes, err := b.list("sources")
	return ok && err == nil && micState(nodes) == want
}
func (b *board) Inspect() panel.Observation {
	o := panel.Observation{Levels: map[string]*int{}, Mic: "unavailable", Bus: -1}
	sinks, err := b.list("sinks")
	if err == nil {
		for _, s := range sinks {
			if s.Name == "airplay" {
				o.Air = s.State == "RUNNING"
				continue
			}
			if len(s.Volume) == 0 {
				continue
			}
			peak := 0
			for _, ch := range s.Volume {
				peak = max(peak, ch.Value)
			}
			pct := (peak*100 + 32768) / 65536
			switch s.Name {
			case musicBus:
				o.Bus = pct
			case "master", "tts", "alarm":
				pct = min(100, pct)
				o.Levels[s.Name] = &pct
			}
		}
	}
	sources, err := b.list("sources")
	if err == nil {
		o.Mic = micState(sources)
		for _, s := range sources {
			if strings.HasPrefix(s.Name, "bluez_source.") && s.State == "RUNNING" {
				o.Bluetooth = true
			}
		}
	}
	b.btPath, o.BTState = b.findBT(sources)
	if b.ctx != nil {
		if obj, err := remote(); err == nil {
			readAirStatus(b.ctx, obj, &o)
		}
	}
	return o
}
func (b *board) Level(role string, pct int) error {
	if pct < 0 || pct > 100 {
		return errors.New("bad level")
	}
	switch role {
	case "master", "tts", "alarm":
	default:
		return errors.New("bad sink")
	}
	_, err := b.run("set-sink-volume", role, fmt.Sprintf("%d%%", pct))
	return err
}
func (b *board) Duck(on bool) error {
	target := 100
	if on {
		target = 50
	}
	if b.fadeTo == nil {
		_, err := b.run("set-sink-volume", musicBus, fmt.Sprintf("%d%%", target))
		return err
	}
	// Only the controller sends requests.
	select {
	case <-b.fadeTo:
	default:
	}
	b.fadeTo <- target
	return nil
}
func remote() (dbus.BusObject, error) {
	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	return conn.Object(shairportName, shairportPath), nil
}
func (b *board) Transport(source, op string, v int) error {
	if source == "bluetooth" {
		return b.btControl(op)
	}
	if source == "airplay" {
		obj, err := remote()
		if err != nil {
			return err
		}
		return airCommand(b.ctx, obj, op, v)
	}
	if source == "mpd" {
		// A stalled player must not hold up the privacy key or WS heartbeat.
		command := map[string]string{"pause": "pause 1", "resume": "pause 0", "stop": "stop", "next": "next", "previous": "previous"}[op]
		if command == "" {
			return errors.New("unknown MPD command")
		}
		deadline := time.Now().Add(450 * time.Millisecond)
		d := net.Dialer{Deadline: deadline}
		conn, err := d.DialContext(b.ctx, "tcp", b.player.addr)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err = conn.SetDeadline(deadline); err != nil {
			return err
		}
		input := bufio.NewScanner(conn)
		if !input.Scan() || !strings.HasPrefix(input.Text(), "OK MPD ") {
			return errors.New("bad MPD greeting")
		}
		if _, err = fmt.Fprintln(conn, command); err != nil {
			return err
		}
		if !input.Scan() || input.Text() != "OK" {
			return errors.New("MPD command failed")
		}
		return nil
	}
	return errors.New("unsupported transport")
}
func (b *board) Display(role string, v int) {
	if b.clock != nil {
		vShown := panel.DisplayLevel(role, v)
		switch role {
		case "airplay":
			b.clock.ShowAirPlay(v)
		case "tts":
			b.clock.ShowTagged('U', vShown)
		case "alarm":
			b.clock.ShowTagged('T', vShown)
		default:
			b.clock.ShowVolume(vShown)
		}
	}
	if b.lights != nil {
		b.lights.Flash(volumeColor(max(0, v)), FLASH_MS)
	}
}
func (b *board) Temperature(v int) bool {
	return b.clock != nil && b.clock.ShowTemperature(v)
}
func (b *board) Scene(phase string, blocked bool) {
	b.lights.SetMuted(blocked)
	if blocked && b.clock != nil {
		b.clock.ClearTemperature()
	}
	switch phase {
	case "alarm":
		phase = "thinking"
	case "idle":
		phase = ""
	case "error":
		b.lights.Flash(ring.ERROR_COLOR, ERROR_FLASH_MS)
		phase = ""
	}
	b.lights.SetDialog(phase)
}
func serveV1(ctx context.Context, addr, proxyAddr string, player *mpdLink, lights *ring.Ring, display *clock.Clock) {
	b := &board{ctx: ctx, player: player, lights: lights, clock: display, run: runPulse}
	b.fadeTo = make(chan int, 1)
	go b.fade(ctx)
	s := panel.NewServer()
	var proxy *mpdproxy.Proxy
	if proxyAddr != "" {
		proxy = mpdproxy.New(proxyAddr, player.addr, mpdproxy.Volume{Get: s.Master, Set: func(v int) { s.SetMaster(ctx, v) }})
		go proxy.Serve(ctx)
	}
	dirty := make(chan struct{}, 1)
	go watchPulse(ctx, dirty)
	go watchAirStatus(ctx, dirty)
	if err := s.Run(ctx, addr, b, panel.Feeds{Player: player.statesCh, Dirty: dirty, Keys: touch.StartPanel(ctx, "/dev/input/event0"), Notify: proxy.NotifyVolume}); err != nil {
		log.Fatalf("panel-v1: %v", err)
	}
}

// Shairport maps Play to the AP2 event channel. Resume is DACP only.
func airCommand(ctx context.Context, obj dbus.BusObject, op string, v int) error {
	ctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	method := map[string]string{"volume": "SetAirplayVolume", "pause": "Pause", "resume": "Play", "stop": "Stop", "next": "Next", "previous": "Previous"}[op]
	if method == "" {
		return errors.New("invalid operation")
	}
	var args []any
	if op == "volume" {
		db := float64(v)*0.3 - 30
		if v == 0 {
			db = -144
		}
		args = []any{db}
	}
	return obj.CallWithContext(ctx, remoteIF+"."+method, dbus.FlagNoAutoStart, args...).Err
}
