package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const playerIF = "org.bluez.MediaPlayer1"

type blueObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// An AVRCP target must belong to the A2DP source in PulseAudio. Never pick
// the first paired phone or send a transport command to multiple players.
func selectBT(nodes []pulseNode, objects blueObjects) (dbus.ObjectPath, string) {
	var match dbus.ObjectPath
	var state string
	for path, interfaces := range objects {
		player := interfaces[playerIF]
		status, _ := player["Status"].Value().(string)
		if status != "playing" && status != "paused" {
			continue
		}
		device, _ := player["Device"].Value().(dbus.ObjectPath)
		if device == "" || !strings.HasPrefix(string(path), string(device)+"/player") {
			continue
		}
		addr, _ := objects[device]["org.bluez.Device1"]["Address"].Value().(string)
		connected, _ := objects[device]["org.bluez.Device1"]["Connected"].Value().(bool)
		if addr == "" || !connected {
			continue
		}
		prefix := "bluez_source." + strings.ReplaceAll(addr, ":", "_") + "."
		for _, n := range nodes {
			if !strings.HasPrefix(n.Name, prefix) {
				continue
			}
			if match != "" && match != path {
				return "", ""
			}
			match = path
			state = status
		}
	}
	return match, state
}
func (b *board) findBT(nodes []pulseNode) (dbus.ObjectPath, string) {
	active := false
	for _, n := range nodes {
		if strings.HasPrefix(n.Name, "bluez_source.") {
			active = true
			break
		}
	}
	if !active {
		return "", ""
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(b.ctx, 350*time.Millisecond)
	defer cancel()
	var objects blueObjects
	err = conn.Object("org.bluez", "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", dbus.FlagNoAutoStart).Store(&objects)
	if err != nil {
		return "", ""
	}
	return selectBT(nodes, objects)
}
func (b *board) btControl(op string) error {
	method := map[string]string{"pause": "Pause", "resume": "Play", "stop": "Stop", "next": "Next", "previous": "Previous"}[op]
	if method == "" || b.btPath == "" {
		return errors.New("no unique Bluetooth target")
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(b.ctx, 500*time.Millisecond)
	defer cancel()
	return conn.Object("org.bluez", b.btPath).CallWithContext(ctx, playerIF+"."+method, dbus.FlagNoAutoStart).Err
}
