package main

import (
	"context"
	"reflect"
	"testing"

	"github.com/godbus/dbus/v5"
	"marusia-d/internal/panel"
)

type airBus struct {
	dbus.BusObject
	t     *testing.T
	calls []string
}

func (b *airBus) CallWithContext(ctx context.Context, method string, flags dbus.Flags, args ...any) *dbus.Call {
	if _, ok := ctx.Deadline(); !ok || flags != dbus.FlagNoAutoStart {
		b.t.Fatal("unbounded call or autostart")
	}
	b.calls = append(b.calls, method)
	switch method {
	case propertiesIF + ".GetAll":
		if !reflect.DeepEqual(args, []any{remoteIF}) {
			b.t.Fatalf("unexpected args %v", args)
		}
		return &dbus.Call{Body: []any{map[string]dbus.Variant{
			"Available":   dbus.MakeVariant(false),
			"StreamType":  dbus.MakeVariant("Realtime"),
			"PlayerState": dbus.MakeVariant("Playing"),
		}}}
	case propertiesIF + ".Get":
		if !reflect.DeepEqual(args, []any{advancedIF, "PlaybackStatus"}) {
			b.t.Fatalf("unexpected args %v", args)
		}
		return &dbus.Call{Body: []any{dbus.MakeVariant("Paused")}}
	}
	if len(args) != 0 {
		b.t.Fatalf("unexpected args %v", args)
	}
	return &dbus.Call{}
}
func TestRealtimeDBus(t *testing.T) {
	b := &airBus{t: t}
	ctx := context.Background()
	var o panel.Observation
	readAirStatus(ctx, b, &o)
	if o.AirStream != "Realtime" || o.AirPlayer != "Playing" || o.AirSender != "Paused" || o.Remote {
		t.Fatal(o)
	}
	for _, op := range []string{"pause", "resume", "stop"} {
		if err := airCommand(ctx, b, op, 0); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(b.calls, []string{propertiesIF + ".GetAll", propertiesIF + ".Get", remoteIF + ".Pause", remoteIF + ".Play", remoteIF + ".Stop"}) {
		t.Fatal(b.calls)
	}
}
