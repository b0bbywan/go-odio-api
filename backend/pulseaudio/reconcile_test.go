package pulseaudio

import (
	"reflect"
	"slices"
	"testing"

	"github.com/jfreymuth/pulse/proto"

	"github.com/b0bbywan/go-odio-api/config"
)

func module(index uint32, name, args string) *proto.GetModuleInfoReply {
	return &proto.GetModuleInfoReply{ModuleIndex: index, ModuleName: name, ModuleArgs: args}
}

func unload(index uint32, name string) moduleAction {
	return moduleAction{kind: actionUnload, module: name, index: index}
}

const (
	tcpModule      = "module-native-protocol-tcp"
	zeroconfModule = "module-zeroconf-publish"
	remapModule    = "module-remap-sink"

	tcpArgs = "auth-ip-acl=127.0.0.1;192.168.1.0/24 port=4713"
	// as loaded by odios pulse-tcp.sh on a 192.168.1.x LAN
	legacyTCPArgs = "auth-ip-acl=127.0.0.1;192.168.1.0/24"
	// as loaded by the pulse-mono.sh workaround of odios discussion #86
	workaroundMonoArgs = "master=" + workaroundMaster + " sink_name=mono sink_properties=device.description=Mono channels=1 channel_map=mono"
)

const workaroundMaster = "alsa_output.platform-3f00b840.mailbox.stereo-fallback"

var (
	loadTCP      = moduleAction{kind: actionLoad, module: tcpModule, args: tcpArgs}
	loadZeroconf = moduleAction{kind: actionLoad, module: zeroconfModule, optional: true}
	// on the default sink, which it then takes
	loadMono = []moduleAction{
		{kind: actionLoad, module: remapModule, args: monoArgs},
		{kind: actionSetDefault, sink: "mono"},
	}
	restoreMaster = moduleAction{kind: actionSetDefault, sink: workaroundMaster, optional: true}

	ownedTCP      = record{Index: 21, Name: tcpModule, Args: tcpArgs}
	ownedZeroconf = record{Index: 22, Name: zeroconfModule}
	ownedMono     = record{Index: 30, Name: remapModule, Args: monoArgs}
)

func TestPlan(t *testing.T) {
	tests := []struct {
		name        string
		edit        func(*config.ProcessingConfig)
		unwanted    bool
		def         string // default sink, the workaround master if empty
		owned       []record
		wantMono    []moduleAction
		wantNetwork []moduleAction
	}{
		{
			name:        "nothing owned",
			wantMono:    loadMono,
			wantNetwork: []moduleAction{loadTCP, loadZeroconf},
		},
		{
			name:  "owned as specified",
			def:   "mono",
			owned: []record{ownedTCP, ownedZeroconf, ownedMono},
		},
		{
			name:  "mono on another master",
			owned: []record{ownedTCP, ownedZeroconf, {Index: 30, Name: remapModule, Args: "channel_map=mono channels=1 master=alsa_output.hdmi sink_name=mono sink_properties=device.description=Mono"}},
		},
		{
			name:        "config changed reloads",
			edit:        func(c *config.ProcessingConfig) { c.NetworkSink.Port = 4714 },
			owned:       []record{ownedTCP, ownedZeroconf, ownedMono},
			wantNetwork: []moduleAction{unload(21, tcpModule), {kind: actionLoad, module: tcpModule, args: "auth-ip-acl=127.0.0.1;192.168.1.0/24 port=4714"}},
		},
		{
			name:        "acl drift reloads",
			owned:       []record{{Index: 21, Name: tcpModule, Args: "auth-ip-acl=127.0.0.1;192.168.0.0/24 port=4713"}, ownedZeroconf, ownedMono},
			wantNetwork: []moduleAction{unload(21, tcpModule), loadTCP},
		},
		{
			name:        "mono drift reloads on its master",
			def:         "mono",
			owned:       []record{{Index: 30, Name: remapModule, Args: "master=" + workaroundMaster + " sink_name=mono channels=2"}},
			wantMono:    slices.Concat([]moduleAction{restoreMaster, unload(30, remapModule)}, loadMono),
			wantNetwork: []moduleAction{loadTCP, loadZeroconf},
		},
		{
			name:        "unwanted unloaded",
			unwanted:    true,
			def:         "mono",
			owned:       []record{ownedTCP, ownedZeroconf, ownedMono},
			wantMono:    []moduleAction{restoreMaster, unload(30, remapModule)},
			wantNetwork: []moduleAction{unload(21, tcpModule), unload(22, zeroconfModule)},
		},
		{
			name:     "unwanted mono, another default left alone",
			unwanted: true,
			def:      "bluez_sink.00_11_22_33_44_55.a2dp_sink",
			owned:    []record{ownedMono},
			wantMono: []moduleAction{unload(30, remapModule)},
		},
		{
			name:        "duplicate owned instance unloaded",
			owned:       []record{ownedTCP, ownedZeroconf, {Index: 23, Name: zeroconfModule}},
			wantMono:    loadMono,
			wantNetwork: []moduleAction{unload(23, zeroconfModule)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := processingCfg()
			if tt.edit != nil {
				tt.edit(cfg)
			}
			def := tt.def
			if def == "" {
				def = workaroundMaster
			}

			got := map[featureName][]moduleAction{}
			for _, f := range buildFeatures(cfg, ServerPulse, hostAddrs(t, "192.168.1.42/24")) {
				// as reconcileFeature passes them: the feature's own records,
				// never another feature's.
				own := slices.DeleteFunc(slices.Clone(tt.owned), func(r record) bool {
					return !slices.ContainsFunc(f.modules, func(s moduleSpec) bool { return s.name == r.Name })
				})
				got[f.name] = f.plan(own, !tt.unwanted, def)
			}

			want := map[featureName][]moduleAction{
				featureMono:        tt.wantMono,
				featureNetworkSink: tt.wantNetwork,
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("plan =\n  %+v\nwant\n  %+v", got, want)
			}
		})
	}
}

func TestOrphanActions(t *testing.T) {
	got := orphanActions([]record{ownedMono, ownedTCP}, "mono")

	want := []moduleAction{restoreMaster, unload(30, remapModule), unload(21, tcpModule)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("orphanActions =\n  %+v\nwant\n  %+v", got, want)
	}
}

// orDefault falls back to def when the case names no current default sink.
func orDefault(cur, def string) string {
	if cur == "" {
		return def
	}
	return cur
}

// The multi-output group: one null sink taking the default, one optional
// loopback per output, each held back by its own delay.
func TestPlanMultiOutput(t *testing.T) {
	const (
		analogSink = "alsa_output.pci-0000_00_10.0.analog-stereo"
		btSink     = "bluez_sink.20_20_07_21_1D_5B.a2dp_sink"
		def        = "snapin"

		nullModule = nullSinkModule
		nullArgs   = "sink_name=" + multiSink + ` sink_properties="device.description=Multi-output group"`
	)
	// as formatModuleArgs writes them: keys sorted, values with spaces quoted
	loopArgs := func(sink, delay string) string {
		return "latency_msec=" + delay +
			" sink=" + sink +
			` sink_input_properties="media.name=Multi-out:` + sink +
			" media.role=music" +
			" module-stream-restore.id=sink-input-by-application-name:odio-multi-" + sink +
			`" source=` + multiSink + ".monitor"
	}
	loadNull := moduleAction{kind: actionLoad, module: nullModule, args: nullArgs, restore: def}
	setMulti := moduleAction{kind: actionSetDefault, sink: multiSink}
	loadLoop := func(sink, delay string) moduleAction {
		return moduleAction{kind: actionLoad, module: loopModule, args: loopArgs(sink, delay), optional: true}
	}
	nullRec := record{Index: 40, Name: nullModule, Args: nullArgs, Restore: def}
	loopRec := func(index uint32, sink, delay string) record {
		return record{Index: index, Name: loopModule, Args: loopArgs(sink, delay)}
	}
	both := []record{nullRec, loopRec(41, analogSink, "150"), loopRec(42, btSink, "100")}

	tests := []struct {
		name    string
		edit    func(*config.MultiOutputConfig)
		enabled bool
		owned   []record
		// cur is the server's current default sink: the group's own while it
		// is loaded, the one it replaced before that.
		cur  string
		want []moduleAction
	}{
		{
			name:    "nothing owned loads the group",
			enabled: true,
			want:    []moduleAction{loadNull, setMulti, loadLoop(analogSink, "150"), loadLoop(btSink, "100")},
		},
		{
			name:    "as specified",
			enabled: true,
			owned:   both,
		},
		{
			name:    "delay changed reloads that loopback only",
			edit:    func(c *config.MultiOutputConfig) { c.Outputs[0].DelayMs = 175 },
			enabled: true,
			owned:   both,
			want: []moduleAction{
				{kind: actionUnload, module: loopModule, index: 41},
				loadLoop(analogSink, "175"),
			},
		},
		{
			name: "output removed from config unloads its loopback",
			edit: func(c *config.MultiOutputConfig) {
				c.Outputs = c.Outputs[:1]
			},
			enabled: true,
			owned:   both,
			want:    []moduleAction{{kind: actionUnload, module: loopModule, index: 42}},
		},
		{
			name:    "duplicate loopback unloaded",
			enabled: true,
			owned:   slices.Concat(both, []record{loopRec(43, analogSink, "150")}),
			want:    []moduleAction{{kind: actionUnload, module: loopModule, index: 43}},
		},
		{
			name: "unwanted hands the default back and unloads",
			owned: []record{
				nullRec,
				loopRec(41, analogSink, "150"),
				{Index: 44, Name: loopModule, Args: loopArgs(btSink, "999")},
			},
			// the group took the default while it was loaded
			cur: multiSink,
			want: []moduleAction{
				{kind: actionSetDefault, sink: def, optional: true},
				{kind: actionUnload, module: nullModule, index: 40},
				{kind: actionUnload, module: loopModule, index: 41},
				{kind: actionUnload, module: loopModule, index: 44},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := processingCfg()
			cfg.MultiOutput = &config.MultiOutputConfig{
				Enabled: true,
				Outputs: []config.MultiOutputSink{
					{Sink: analogSink, DelayMs: 150},
					{Sink: btSink, DelayMs: 100},
				},
			}
			if tt.edit != nil {
				tt.edit(cfg.MultiOutput)
			}

			var f feature
			for _, b := range buildFeatures(cfg, ServerPulse, nil) {
				if b.name == featureMultiOutput {
					f = b
				}
			}
			if f.name != featureMultiOutput {
				t.Fatal("multi output feature not built")
			}

			got := f.plan(tt.owned, tt.enabled, orDefault(tt.cur, def))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("plan =\n  %+v\nwant\n  %+v", got, tt.want)
			}
		})
	}
}
