package main

import (
	"errors"
	"github.com/godbus/dbus/v5"
	"reflect"
	"strings"
	"testing"
)

func TestPulseRoles(t *testing.T) {
	var writes []string
	b := board{run: func(args ...string) ([]byte, error) {
		key := strings.Join(args, " ")
		switch key {
		case "--format=json list sinks":
			return []byte(`[{"name":"airplay","state":"IDLE","volume":{"mono":{"value":65536}}},{"name":"master","volume":{"front-left":{"value":78643}}},{"name":"music_bus","volume":{"mono":{"value":32768}}},{"name":"tts","volume":{"mono":{"value":22938}}}]`), nil
		case "--format=json list sources":
			return []byte(`[{"name":"airplay.monitor","mute":false}]`), nil
		default:
			writes = append(writes, key)
			return nil, nil
		}
	}}
	o := b.Inspect()
	if o.Mic != "unavailable" || o.Air || o.Bluetooth || o.Bus != 50 || *o.Levels["master"] != 100 || *o.Levels["tts"] != 35 {
		t.Fatal(o)
	}
	if b.Level("airplay", 25) == nil || b.Level("master", 101) == nil {
		t.Fatal("bad write")
	}
	if b.Duck(true) != nil || b.Level("master", 55) != nil || b.Level("alarm", 45) != nil || b.Duck(false) != nil {
		t.Fatal(writes)
	}
	want := []string{"set-sink-volume music_bus 50%", "set-sink-volume master 55%", "set-sink-volume alarm 45%", "set-sink-volume music_bus 100%"}
	if !reflect.DeepEqual(writes, want) {
		t.Fatal(writes)
	}
}
func TestMuteVerification(t *testing.T) {
	var cmd []string
	b := board{run: func(args ...string) ([]byte, error) {
		cmd = append(cmd, strings.Join(args, " "))
		if args[0] == "--format=json" {
			return []byte(`[{"name":"alsa_input.micboost","mute":true},{"name":"micboost_echo_cancel","mute":true}]`), nil
		}
		if args[1] == "alsa_input.micboost" && args[2] == "0" {
			return nil, errors.New("unavailable")
		}
		return nil, nil
	}}
	if !b.Gate(true) || b.Gate(false) {
		t.Fatal(cmd)
	}
	if strings.Contains(strings.Join(cmd, "\n"), "micboost_echo_cancel 0") {
		t.Fatal("opened after failure", cmd)
	}
}

func TestBluetoothSelection(t *testing.T) {
	d := dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF")
	p := d + "/player0"
	nodes := []pulseNode{{Name: "bluez_source.AA_BB_CC_DD_EE_FF.a2dp_source"}}
	objs := blueObjects{
		d: {"org.bluez.Device1": {"Address": dbus.MakeVariant("AA:BB:CC:DD:EE:FF"), "Connected": dbus.MakeVariant(true)}},
		p: {playerIF: {"Status": dbus.MakeVariant("paused"), "Device": dbus.MakeVariant(d)}},
	}
	if path, state := selectBT(nodes, objs); path != p || state != "paused" {
		t.Fatal(path, state)
	}
	objs[d+"/player1"] = objs[p]
	if path, _ := selectBT(nodes, objs); path != "" {
		t.Fatal("ambiguous target")
	}
	if path, _ := selectBT(nil, objs); path != "" {
		t.Fatal("inactive target")
	}
}
