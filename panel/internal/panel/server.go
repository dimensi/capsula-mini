package panel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/gorilla/websocket"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type peer struct {
	send chan []Command
	stop chan struct{}
}
type input struct {
	from *peer
	data []byte
}
type Server struct {
	active      sync.Mutex
	join, leave chan *peer
	input       chan input
	dlna        chan int
	master      atomic.Int32
}

func NewServer() *Server {
	s := &Server{join: make(chan *peer), leave: make(chan *peer), input: make(chan input), dlna: make(chan int, 16)}
	s.master.Store(-1)
	return s
}
func (s *Server) Master() int { return int(s.master.Load()) }
func (s *Server) SetMaster(ctx context.Context, v int) {
	if v >= 0 && v <= 100 {
		select {
		case s.dlna <- v:
		case <-ctx.Done():
		}
	}
}
func (s *Server) Handler(ctx context.Context) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || r.Header.Get("Origin") != "" || r.Host != r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() {
			http.Error(w, "local adapter only", 403)
			return
		}
		if !s.active.TryLock() {
			http.Error(w, "busy", 409)
			return
		}
		defer s.active.Unlock()
		u := websocket.Upgrader{HandshakeTimeout: 2 * time.Second}
		ws, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		p := &peer{make(chan []Command, 32), make(chan struct{})}
		select {
		case s.join <- p:
		case <-ctx.Done():
			return
		}
		defer func() {
			select {
			case s.leave <- p:
			case <-ctx.Done():
			}
		}()
		closed := make(chan struct{})
		defer close(closed)
		ws.SetReadLimit(8192)
		ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(3 * time.Second)) })
		go func() {
			defer ws.Close()
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)) != nil {
						return
					}
				case frames := <-p.send:
					for _, cmd := range frames {
						ws.SetWriteDeadline(time.Now().Add(time.Second))
						if ws.WriteJSON(cmd) != nil {
							return
						}
					}
				case <-ctx.Done():
					return
				case <-closed:
					return
				case <-p.stop:
					return
				}
			}
		}()
		for {
			typ, raw, err := ws.ReadMessage()
			if err != nil || typ != websocket.TextMessage {
				return
			}
			select {
			case s.input <- input{p, raw}:
			case <-p.stop:
				return
			case <-ctx.Done():
				return
			}
		}
	})
}

type Feeds struct {
	Dirty  <-chan struct{}
	Keys   <-chan uint16
	Player <-chan string
	Notify func()
}

func (s *Server) Run(ctx context.Context, addr string, hw Hardware, f Feeds) error {
	if host, _, err := net.SplitHostPort(addr); err != nil || host != "127.0.0.1" {
		return errors.New("panel requires IPv4 loopback")
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	air := make(chan airEvent, 128)
	go readAir(ctx, "/run/marusia-airplay/metadata", air)
	srv := &http.Server{Handler: s.Handler(ctx), ReadHeaderTimeout: 2 * time.Second}
	defer srv.Close()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Print(err)
		}
	}()
	s.loop(ctx, New(hw), f, air)
	return nil
}

func (s *Server) loop(ctx context.Context, m *Controller, f Feeds, air <-chan airEvent) {
	var client *peer
	var gestures taps
	var hold repeatKey
	drop := func() {
		if client != nil {
			close(client.stop)
			client = nil
			m.disconnect()
		}
	}
	send := func(msg []Command) {
		if len(msg) == 0 || client == nil {
			return
		}
		select {
		case client.send <- msg:
		default:
			drop()
		}
	}
	syncMaster := func() {
		v := -1
		if ptr := m.state.Levels["master"]; ptr != nil {
			v = *ptr
		}
		if int(s.master.Swap(int32(v))) != v && f.Notify != nil {
			f.Notify()
		}
	}
	m.gate(true)
	m.observe(m.hw.Inspect(), time.Now())
	syncMaster()
	defer func() { m.hw.Gate(true); m.hw.Duck(false) }()
	t := time.NewTicker(8 * time.Second)
	defer t.Stop()
	refresh := time.NewTimer(time.Hour)
	defer refresh.Stop()
	for {
		before := m.Snapshot().Data.(State)
		var out []Command
		select {
		case <-ctx.Done():
			return
		case p := <-s.join:
			var b [16]byte
			rand.Read(b[:])
			client = p
			send([]Command{m.connect(hex.EncodeToString(b[:]))})
			continue
		case p := <-s.leave:
			if p == client {
				drop()
			}
			continue
		case in := <-s.input:
			if in.from != client {
				continue
			}
			replies, err := m.receive(in.data)
			if err != nil {
				drop()
			} else {
				send(replies)
			}
			syncMaster()
			continue
		case key := <-f.Keys:
			if hold.input(m, key) {
				out = gestures.press(m, key)
			}
		case <-hold.deadline:
			hold.repeat(m)
		case <-gestures.deadline:
			gestures.fire(m)
		case state := <-f.Player:
			m.mpd = state
			m.update()
		case v := <-s.dlna:
			m.change(request{Op: "set_level", Target: "master", Value: &v})
		case ev := <-air:
			m.metadata(ev, time.Now())
			if ev.code == "pbeg" {
				refresh.Reset(600 * time.Millisecond)
			}
		case <-t.C:
			m.observe(m.hw.Inspect(), time.Now())
		case <-refresh.C:
			m.observe(m.hw.Inspect(), time.Now())
		case <-f.Dirty:
			refresh.Reset(180 * time.Millisecond)
		}
		if m.changed(before) {
			out = append(out, m.Snapshot())
		}
		send(out)
		syncMaster()
	}
}
