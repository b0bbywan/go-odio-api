package api

import (
	"strings"

	"github.com/b0bbywan/go-odio-api/backend/bluetooth"
	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
)

// enrichMultiOutput fills the labels of group outputs that are away. PulseAudio
// drops a Bluetooth sink together with its description, so a disconnected
// device checked into the group would otherwise show its raw sink id — the
// address it was known by. The paired device list still knows its name.
func enrichMultiOutput(info *pulseaudio.MultiOutputInfo, devices []bluetooth.BluetoothDevice) {
	if info == nil {
		return
	}
	for i := range info.Outputs {
		o := &info.Outputs[i]
		if o.Description != "" {
			continue
		}
		mac := bluezMAC(o.Sink)
		if mac == "" {
			continue
		}
		for _, d := range devices {
			if strings.EqualFold(d.Address, mac) {
				o.Description = d.Name
				break
			}
		}
	}
}

// bluezMAC reads the device address out of a Bluetooth sink's name:
// bluez_sink.A4_77_58_3B_CB_CA.a2dp_sink → A4:77:58:3B:CB:CA. It is empty for
// anything that is not a Bluetooth sink.
func bluezMAC(sink string) string {
	rest, ok := strings.CutPrefix(sink, "bluez_sink.")
	if !ok {
		return ""
	}
	mac, _, ok := strings.Cut(rest, ".")
	if !ok {
		return ""
	}
	return strings.ReplaceAll(mac, "_", ":")
}

// deviceNames is the paired device list a nil backend has none of.
func deviceNames(bt *bluetooth.BluetoothBackend) []bluetooth.BluetoothDevice {
	if bt == nil {
		return nil
	}
	return bt.GetDevices()
}
