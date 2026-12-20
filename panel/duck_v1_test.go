package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMusicFadeAndRestore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writes := make(chan string, 16)
	done := make(chan struct{})
	b := board{fadeTo: make(chan int, 1), run: func(args ...string) ([]byte, error) {
		writes <- strings.Join(args, " ")
		return nil, nil
	}}
	go func() { defer close(done); b.fade(ctx) }()
	check := func(level string) {
		t.Helper()
		select {
		case got := <-writes:
			if got != "set-sink-volume music_bus "+level {
				t.Fatal(got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no gain change")
		}
	}
	b.Duck(true)
	for _, s := range []string{"90%", "80%", "70%", "60%", "50%"} {
		check(s)
	}
	b.Duck(false)
	for _, s := range []string{"60%", "70%", "80%", "90%", "100%"} {
		check(s)
	}
	cancel()
	check("100%")
	<-done
}
