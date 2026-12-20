package main

import (
	"context"
	"fmt"
	"time"
)

// One writer for all fades. A new request reverses the fade from its current
// level. Running pactl on this worker keeps the key and WS loop responsive.
func (b *board) fade(ctx context.Context) {
	current, target := 100, 100
	var tick <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			b.run("set-sink-volume", musicBus, "100%")
			return
		case target = <-b.fadeTo:
			tick = time.After(0)
		case <-tick:
			next := current + max(-10, min(10, target-current))
			tick = nil
			if _, err := b.run("set-sink-volume", musicBus, fmt.Sprintf("%d%%", next)); err != nil {
				// A fresh observation will retry after a PulseAudio failure.
				continue
			}
			current = next
			if current != target {
				tick = time.After(40 * time.Millisecond)
			}
		}
	}
}
