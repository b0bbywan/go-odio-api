package pulseaudio

import (
	"reflect"
	"slices"
	"testing"

	"github.com/b0bbywan/go-odio-api/config"
)

// processingCfg is mono and the network sink enabled and on at boot, the
// network sink on the default port with the derived acl. The Multi Output
// group is built from membership, not config: see newMultiProcessing.
func processingCfg() *config.ProcessingConfig {
	return &config.ProcessingConfig{
		Mono:             &config.MonoConfig{Enabled: true, OnBoot: true},
		NetworkSink:      &config.NetworkSinkConfig{Enabled: true, OnBoot: true, Port: 4713, ACL: true},
		ZeroconfDiscover: &config.ZeroconfDiscoverConfig{},
	}
}

func TestBuildFeatures_OnlyEnabled(t *testing.T) {
	cfg := processingCfg()
	cfg.Mono.Enabled = false

	got := buildFeatures(cfg, ServerPulse, nil, nil)
	if len(got) != 2 || got[0].name != featureNetworkSink || got[1].name != featureMultiOutput {
		t.Errorf("buildFeatures = %+v, want the network sink and the always-on group", got)
	}

	// Toggles off, the group stays: it is an output, not a toggle.
	cfg.NetworkSink.Enabled = false
	got = buildFeatures(cfg, ServerPulse, nil, nil)
	if len(got) != 1 || got[0].name != featureMultiOutput {
		t.Errorf("buildFeatures = %+v, want the group alone", got)
	}
	if got := buildFeatures(nil, ServerPulse, nil, nil); got != nil {
		t.Errorf("buildFeatures(nil) = %+v, want nil", got)
	}
}

func TestBuildFeatures_Mono(t *testing.T) {
	cfg := processingCfg()
	cfg.Mono.OnBoot = false

	got := buildFeatures(cfg, ServerPulse, nil, nil)[0]

	want := feature{
		name:   featureMono,
		onBoot: false,
		modules: []moduleSpec{{
			name: "module-remap-sink",
			args: map[string]string{
				"sink_name":       "mono",
				"channels":        "1",
				"channel_map":     "mono",
				"sink_properties": "device.description=Mono",
			},
			ignore:       []string{"master"},
			takesDefault: true,
			intoDefault:  true,
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mono = %+v, want %+v", got, want)
	}
}

func TestBuildFeatures_NetworkSink(t *testing.T) {
	lan := []string{"192.168.1.42/24"}
	tests := []struct {
		name     string
		kind     AudioServerKind
		addrs    []string
		edit     func(*config.NetworkSinkConfig)
		wantArgs map[string]string
		wantErr  error
	}{
		{
			name:     "derived acl",
			kind:     ServerPulse,
			addrs:    lan,
			wantArgs: map[string]string{"port": "4713", "auth-ip-acl": "127.0.0.1;192.168.1.0/24"},
		},
		{
			name:     "custom port",
			kind:     ServerPulse,
			addrs:    lan,
			edit:     func(c *config.NetworkSinkConfig) { c.Port = 4714 },
			wantArgs: map[string]string{"port": "4714", "auth-ip-acl": "127.0.0.1;192.168.1.0/24"},
		},
		{
			name:     "extra acl",
			kind:     ServerPulse,
			addrs:    lan,
			edit:     func(c *config.NetworkSinkConfig) { c.ExtraACL = []string{"10.8.0.0/24"} },
			wantArgs: map[string]string{"port": "4713", "auth-ip-acl": "127.0.0.1;192.168.1.0/24;10.8.0.0/24"},
		},
		{
			name:     "no acl",
			kind:     ServerPulse,
			addrs:    lan,
			edit:     func(c *config.NetworkSinkConfig) { c.ACL = false },
			wantArgs: map[string]string{"port": "4713", "auth-anonymous": "1"},
		},
		{
			name:     "no acl on pipewire",
			kind:     ServerPipeWire,
			addrs:    lan,
			edit:     func(c *config.NetworkSinkConfig) { c.ACL = false },
			wantArgs: map[string]string{"port": "4713", "auth-anonymous": "1"},
		},
		{
			name:     "acl on pipewire",
			kind:     ServerPipeWire,
			addrs:    lan,
			wantArgs: map[string]string{"port": "4713"},
			wantErr:  errACLUnsupported,
		},
		{
			name:     "no LAN subnet",
			kind:     ServerPulse,
			addrs:    []string{"82.64.1.2/24"},
			wantArgs: map[string]string{"port": "4713", "auth-ip-acl": "127.0.0.1"},
			wantErr:  errNoLANSubnet,
		},
		{
			name:     "extra acl without LAN subnet",
			kind:     ServerPulse,
			edit:     func(c *config.NetworkSinkConfig) { c.ExtraACL = []string{"10.8.0.0/24"} },
			wantArgs: map[string]string{"port": "4713", "auth-ip-acl": "127.0.0.1;10.8.0.0/24"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := processingCfg()
			if tt.edit != nil {
				tt.edit(cfg.NetworkSink)
			}

			got := buildFeatures(cfg, tt.kind, hostAddrs(t, tt.addrs...), nil)[1]

			want := feature{
				name:   featureNetworkSink,
				onBoot: true,
				err:    tt.wantErr,
				modules: []moduleSpec{
					{name: "module-native-protocol-tcp", args: tt.wantArgs},
					{name: "module-zeroconf-publish", args: map[string]string{}, optional: true},
				},
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("network sink = %+v, want %+v", got, want)
			}
		})
	}
}

func TestBuildFeatures_ZeroconfDiscover(t *testing.T) {
	cfg := processingCfg()
	cfg.ZeroconfDiscover = &config.ZeroconfDiscoverConfig{Enabled: true, OnBoot: true}

	got := buildFeatures(cfg, ServerPulse, nil, nil)[2]

	want := feature{
		name:    featureZeroconfDiscover,
		onBoot:  true,
		modules: []moduleSpec{{name: "module-zeroconf-discover", args: map[string]string{}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("zeroconf discover = %+v, want %+v", got, want)
	}
}

func TestBuildFeatures_MultiOutput(t *testing.T) {
	members := []MultiOutputMember{
		{Sink: "snapin", DelayMs: 0},
		{Sink: "alsa_output.pci-0000_00_10.0.analog-stereo", DelayMs: 150},
		{Sink: "bluez_sink.00_11_22_33_44_55.a2dp_sink", DelayMs: 100},
	}

	got := buildFeatures(processingCfg(), ServerPulse, nil, members)
	i := slices.IndexFunc(got, func(f feature) bool { return f.name == featureMultiOutput })
	if i < 0 {
		t.Fatal("multi output feature not built")
	}
	gotOne := got[i]

	want := feature{
		name:     featureMultiOutput,
		alwaysOn: true,
		modules: []moduleSpec{
			{
				name: "module-null-sink",
				args: map[string]string{
					"sink_name":       multiSink,
					"sink_properties": "device.description=Multi-output",
				},
				takesDefault: true,
			},
			{
				name: "module-loopback",
				args: map[string]string{
					"source":                multiSink + ".monitor",
					"sink":                  "snapin",
					"latency_msec":          "1", // PulseAudio rejects 0
					"sink_input_properties": loopbackProps("snapin"),
				},
				optional: true,
			},
			{
				name: "module-loopback",
				args: map[string]string{
					"source":                multiSink + ".monitor",
					"sink":                  "alsa_output.pci-0000_00_10.0.analog-stereo",
					"latency_msec":          "150",
					"sink_input_properties": loopbackProps("alsa_output.pci-0000_00_10.0.analog-stereo"),
				},
				optional: true,
			},
			{
				name: "module-loopback",
				args: map[string]string{
					"source":                multiSink + ".monitor",
					"sink":                  "bluez_sink.00_11_22_33_44_55.a2dp_sink",
					"latency_msec":          "100",
					"sink_input_properties": loopbackProps("bluez_sink.00_11_22_33_44_55.a2dp_sink"),
				},
				optional: true,
			},
		},
	}
	if !reflect.DeepEqual(gotOne, want) {
		t.Errorf("multi output = %+v, want %+v", gotOne, want)
	}
}

// A sink name carrying proplist metacharacters stays inside one property
// entry, so the loaded arguments still parse.
func TestLoopbackProps_Sanitize(t *testing.T) {
	got := loopbackProps(`weird "sink" \ name`)

	want := "media.name=Multi-out:weird--sink----name" +
		" media.role=music" +
		" module-stream-restore.id=sink-input-by-application-name:odio-multi-weird--sink----name"
	if got != want {
		t.Errorf("loopbackProps = %q, want %q", got, want)
	}
	if _, err := parseModuleArgs("sink_input_properties=" + quoteModuleArg(got)); err != nil {
		t.Errorf("props do not parse back: %v", err)
	}
}
