package main

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
	"marusia-d/internal/panel"
)

const (
	shairportName = "org.gnome.ShairportSync"
	shairportPath = "/org/gnome/ShairportSync"
	advancedIF    = shairportName + ".AdvancedRemoteControl"
	propertiesIF  = "org.freedesktop.DBus.Properties"
)

// PlayerState describes the receiver. Realtime may continue carrying silent
// frames while the sender reports Paused through updateMRPlaybackState.
func readAirStatus(ctx context.Context, obj dbus.BusObject, o *panel.Observation) {
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	var values map[string]dbus.Variant
	if obj.CallWithContext(ctx, propertiesIF+".GetAll", dbus.FlagNoAutoStart, remoteIF).Store(&values) != nil {
		return
	}
	o.Remote, _ = values["Available"].Value().(bool)
	o.AirStream, _ = values["StreamType"].Value().(string)
	o.AirPlayer, _ = values["PlayerState"].Value().(string)
	if o.AirStream == "Realtime" {
		var status dbus.Variant
		if obj.CallWithContext(ctx, propertiesIF+".Get", dbus.FlagNoAutoStart, advancedIF, "PlaybackStatus").Store(&status) == nil {
			o.AirSender, _ = status.Value().(string)
		}
	}
}

// Signals wake the existing debounced observer. Read the current properties
// from Shairport itself rather than trusting a signal payload as state.
func watchAirStatus(ctx context.Context, dirty chan<- struct{}) {
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	if conn.AddMatchSignal(dbus.WithMatchSender(shairportName), dbus.WithMatchObjectPath(shairportPath), dbus.WithMatchInterface(propertiesIF), dbus.WithMatchMember("PropertiesChanged")) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case s, ok := <-signals:
			if !ok {
				return
			}
			if s == nil || len(s.Body) != 3 || (s.Body[0] != remoteIF && s.Body[0] != advancedIF) {
				continue
			}
			changed, _ := s.Body[1].(map[string]dbus.Variant)
			invalid, _ := s.Body[2].([]string)
			if len(invalid) == 0 && changed["PlayerState"].Value() == nil && changed["PlaybackStatus"].Value() == nil && changed["StreamType"].Value() == nil {
				continue
			}
			select {
			case dirty <- struct{}{}:
			default:
			}
		}
	}
}
