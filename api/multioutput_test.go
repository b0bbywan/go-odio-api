package api

import (
	"reflect"
	"testing"

	"github.com/b0bbywan/go-odio-api/backend/bluetooth"
	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
)

func TestBluezMAC(t *testing.T) {
	tests := map[string]string{
		"bluez_sink.AA_BB_CC_DD_EE_FF.a2dp_sink":     "AA:BB:CC:DD:EE:FF",
		"bluez_sink.00_11_22_33_44_55.a2dp_sink":     "00:11:22:33:44:55",
		"alsa_output.pci-0000_00_10.0.analog-stereo": "",
		"snapin":            "",
		"bluez_sink.no-dot": "",
	}
	for sink, want := range tests {
		if got := bluezMAC(sink); got != want {
			t.Errorf("bluezMAC(%q) = %q, want %q", sink, got, want)
		}
	}
}

// An output that is away keeps its human name from the paired device list:
// PulseAudio drops the sink, description included, when the device leaves.
func TestEnrichMultiOutput(t *testing.T) {
	devices := []bluetooth.BluetoothDevice{
		{Address: "AA:BB:CC:DD:EE:FF", Name: "Portable Speaker"},
		{Address: "00:11:22:33:44:55", Name: "Kitchen Speaker"},
	}
	info := &pulseaudio.MultiOutputInfo{
		Sink: "odio_multi",
		Outputs: []pulseaudio.MultiOutputMember{
			// away Bluetooth sink without a label: the one to resolve
			{Sink: "bluez_sink.AA_BB_CC_DD_EE_FF.a2dp_sink", DelayMs: 40},
			// away Bluetooth sink already carrying a label of its own
			{Sink: "bluez_sink.00_11_22_33_44_55.a2dp_sink", DelayMs: 100, Description: "bedroom"},
			// away non-Bluetooth output: nothing to resolve from
			{Sink: "hdmi-out", DelayMs: 10},
			// away Bluetooth sink no longer in the paired list
			{Sink: "bluez_sink.DE_AD_BE_EF_00_01.a2dp_sink", DelayMs: 5},
		},
	}

	enrichMultiOutput(info, devices)

	want := []pulseaudio.MultiOutputMember{
		{Sink: "bluez_sink.AA_BB_CC_DD_EE_FF.a2dp_sink", DelayMs: 40, Description: "Portable Speaker"},
		{Sink: "bluez_sink.00_11_22_33_44_55.a2dp_sink", DelayMs: 100, Description: "bedroom"},
		{Sink: "hdmi-out", DelayMs: 10},
		{Sink: "bluez_sink.DE_AD_BE_EF_00_01.a2dp_sink", DelayMs: 5},
	}
	if !reflect.DeepEqual(info.Outputs, want) {
		t.Errorf("outputs =\n  %+v\nwant\n  %+v", info.Outputs, want)
	}
}

// Nothing to enrich on is not a fault.
func TestEnrichMultiOutput_NilSafe(t *testing.T) {
	enrichMultiOutput(nil, nil)
	enrichMultiOutput(&pulseaudio.MultiOutputInfo{}, nil)
}
