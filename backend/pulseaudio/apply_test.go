package pulseaudio

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/jfreymuth/pulse/proto"

	"github.com/b0bbywan/go-odio-api/config"
	"github.com/b0bbywan/go-odio-api/events"
)

// fakeServer keeps a module list and the sinks remap modules add, and records
// every call made to it.
type fakeServer struct {
	mods     []*proto.GetModuleInfoReply
	sinks    []string
	def      string
	next     uint32
	failLoad map[string]error
	failList error
	calls    []string
}

func newFakeServer(def string, mods ...*proto.GetModuleInfoReply) *fakeServer {
	return &fakeServer{mods: mods, sinks: []string{def}, def: def, next: 100}
}

func (f *fakeServer) modules() ([]*proto.GetModuleInfoReply, error) {
	if f.failList != nil {
		return nil, f.failList
	}
	return slices.Clone(f.mods), nil
}

func (f *fakeServer) loadModule(name, args string) (uint32, error) {
	f.calls = append(f.calls, "load "+name+" "+args)
	if err := f.failLoad[name]; err != nil {
		return 0, err
	}
	f.next++
	f.mods = append(f.mods, module(f.next, name, args))
	switch name {
	case remapModule, nullSinkModule:
		parsed, _ := parseModuleArgs(args)
		f.sinks = append(f.sinks, parsed["sink_name"])
	}
	return f.next, nil
}

// restart drops every module and sink but the hardware one, and reuses the
// module indexes.
func (f *fakeServer) restart() {
	f.mods, f.sinks, f.def, f.next, f.calls = nil, []string{hwSink}, hwSink, 100, nil
}

func (f *fakeServer) unloadModule(index uint32) error {
	f.calls = append(f.calls, fmt.Sprintf("unload %d", index))
	i := slices.IndexFunc(f.mods, func(m *proto.GetModuleInfoReply) bool { return m.ModuleIndex == index })
	if i < 0 {
		return errors.New("no such module")
	}
	if f.mods[i].ModuleName == remapModule || f.mods[i].ModuleName == nullSinkModule {
		parsed, _ := parseModuleArgs(f.mods[i].ModuleArgs)
		f.removeSink(parsed["sink_name"])
	}
	f.mods = slices.Delete(f.mods, i, i+1)
	return nil
}

// removeSink drops a sink, falling back to the first one left as default.
func (f *fakeServer) removeSink(name string) {
	f.sinks = slices.DeleteFunc(f.sinks, func(s string) bool { return s == name })
	if f.def == name && len(f.sinks) > 0 {
		f.def = f.sinks[0]
	}
}

func (f *fakeServer) setDefaultSink(name string) error {
	f.calls = append(f.calls, "default "+name)
	if !slices.Contains(f.sinks, name) {
		return errors.New("no such entity")
	}
	f.def = name
	return nil
}

const (
	hwSink   = workaroundMaster
	monoArgs = "channel_map=mono channels=1 master=" + hwSink + " sink_name=mono sink_properties=device.description=Mono"

	nullSinkModule = "module-null-sink"
	loopModule     = "module-loopback"
)

func newTestProcessing(t *testing.T, srv moduleServer, mono, networkSink bool) *processing {
	t.Helper()
	cfg := processingCfg()
	cfg.Mono.OnBoot = mono
	cfg.NetworkSink.OnBoot = networkSink
	cfg.LedgerFile = ledgerPath(t)
	return newProcessing(cfg, srv)
}

// reopen is a new odio on the same server, ledger and state, with cfg.
func reopen(p *processing, cfg *config.ProcessingConfig) *processing {
	cfg.LedgerFile = p.cfg.LedgerFile
	cfg.MultiStateFile = p.cfg.MultiStateFile
	return newProcessing(cfg, p.srv)
}

// reconcile passes the fake's current default sink, as start passes the one it
// just read.
func reconcile(t *testing.T, p *processing, kind AudioServerKind) []ProcessingFeature {
	t.Helper()
	return p.reconcile(kind, p.srv.(*fakeServer).def, hostAddrs(t, "192.168.1.42/24"))
}

// set toggles name like reconcile, with the fake's current default sink.
func set(t *testing.T, p *processing, name featureName, enabled bool, kind AudioServerKind) ([]ProcessingFeature, error) {
	t.Helper()
	return p.set(name, enabled, kind, p.srv.(*fakeServer).def, hostAddrs(t, "192.168.1.42/24"))
}

func assertCalls(t *testing.T, srv *fakeServer, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(srv.calls, want) {
		t.Errorf("calls =\n  %q\nwant\n  %q", srv.calls, want)
	}
}

// assertStatus checks the cached state of name; want is named after it.
func assertStatus(t *testing.T, p *processing, name featureName, want ProcessingFeature) {
	t.Helper()
	want.Name = name
	i := slices.IndexFunc(p.state.Load(), func(f ProcessingFeature) bool { return f.Name == name })
	if i < 0 {
		t.Fatalf("%s state not cached", name)
	}
	if got := p.state.Load()[i]; got != want {
		t.Errorf("%s state = %+v, want %+v", name, got, want)
	}
}

func assertOwned(t *testing.T, p *processing, name featureName, want ...record) {
	t.Helper()
	if got := openLedger(p.ledger.path).modules(name); !reflect.DeepEqual(got, want) {
		t.Errorf("%s saved modules = %+v, want %+v", name, got, want)
	}
}

var (
	active   = ProcessingFeature{State: stateActive}
	disabled = ProcessingFeature{State: stateDisabled}
)

// The always-on group makes processing itself always present: with every
// toggle off it still manages the group's sink.
func TestNewProcessing_AlwaysManaged(t *testing.T) {
	cfg := processingCfg()
	cfg.Mono.Enabled = false
	cfg.NetworkSink.Enabled = false

	if p := newProcessing(cfg, nil); p == nil {
		t.Error("newProcessing = nil, want the group managed")
	}
	if p := newProcessing(nil, nil); p != nil {
		t.Errorf("newProcessing(nil) = %+v, want nil", p)
	}
}

func TestReconcile_LoadsMonoOnTheDefaultSink(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, false)

	changed := reconcile(t, p, ServerPulse)

	// mono takes the default, then the always-on group takes it over.
	assertCalls(t, srv,
		"load "+remapModule+" "+monoArgs, "default mono",
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertStatus(t, p, featureMono, active)
	assertOwned(t, p, featureMono, record{Index: 101, Name: remapModule, Args: monoArgs})
	if srv.def != multiSink {
		t.Errorf("default sink = %s, want %s", srv.def, multiSink)
	}
	want := []ProcessingFeature{
		{Name: featureMono, State: stateActive},
		{Name: featureNetworkSink, State: stateDisabled},
		{Name: featureMultiOutput, State: stateActive},
	}
	if !reflect.DeepEqual(changed, want) {
		t.Errorf("changed = %v, want %v", changed, want)
	}
	if again := reconcile(t, p, ServerPulse); again != nil {
		t.Errorf("second reconcile changed %v, want nothing", again)
	}
}

// Enabled alone, zeroconf discover is enough for odio to manage modules.
func TestReconcile_LoadsZeroconfDiscoverAlone(t *testing.T) {
	cfg := &config.ProcessingConfig{
		Mono:             &config.MonoConfig{},
		NetworkSink:      &config.NetworkSinkConfig{},
		ZeroconfDiscover: &config.ZeroconfDiscoverConfig{Enabled: true, OnBoot: true},
		LedgerFile:       ledgerPath(t),
	}
	srv := newFakeServer(hwSink)
	p := newProcessing(cfg, srv)
	if p == nil {
		t.Fatal("newProcessing = nil, want zeroconf discover managed")
	}

	changed := reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load module-zeroconf-discover ",
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertOwned(t, p, featureZeroconfDiscover, record{Index: 101, Name: "module-zeroconf-discover", Args: ""})
	want := []ProcessingFeature{
		{Name: featureZeroconfDiscover, State: stateActive},
		{Name: featureMultiOutput, State: stateActive},
	}
	if !reflect.DeepEqual(changed, want) {
		t.Errorf("changed = %v, want %v", changed, want)
	}
}

// odios scripts load their own modules: odio must not touch them, nor count
// them as its own.
func TestReconcile_IgnoresForeignModules(t *testing.T) {
	foreign := []*proto.GetModuleInfoReply{
		module(21, tcpModule, legacyTCPArgs),
		module(22, zeroconfModule, ""),
		module(30, remapModule, workaroundMonoArgs),
	}
	srv := newFakeServer(hwSink, foreign...)
	p := newTestProcessing(t, srv, false, false)

	reconcile(t, p, ServerPulse)

	// The foreign modules stay untouched; only the group loads.
	assertCalls(t, srv, "load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink)
	assertStatus(t, p, featureMono, disabled)
	assertStatus(t, p, featureNetworkSink, disabled)

	srv.mods = slices.DeleteFunc(srv.mods, func(m *proto.GetModuleInfoReply) bool { return m.ModuleIndex == 30 })
	if changed := p.refresh(); changed != nil {
		t.Errorf("refresh changed %v on a foreign unload, want nothing", changed)
	}
}

// The port held by a foreign module, odio's load fails and it says so.
func TestReconcile_PortHeldByForeignModule(t *testing.T) {
	srv := newFakeServer(hwSink, module(21, tcpModule, legacyTCPArgs))
	srv.failLoad = map[string]error{tcpModule: errors.New("module initialization failed")}
	p := newTestProcessing(t, srv, false, true)

	reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load "+tcpModule+" "+tcpArgs,
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertStatus(t, p, featureNetworkSink, ProcessingFeature{State: stateError, Error: "module initialization failed"})
}

func TestReconcile_RestoresAfterServerRestart(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, true)
	reconcile(t, p, ServerPulse)

	srv.restart()
	reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load "+remapModule+" "+monoArgs, "default mono",
		"load "+tcpModule+" "+tcpArgs, "load "+zeroconfModule+" ",
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertStatus(t, p, featureMono, active)
	assertStatus(t, p, featureNetworkSink, active)
	assertStatus(t, p, featureMultiOutput, active)
}

func TestReconcile_OdioRestartKeepsItsModules(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, true)
	reconcile(t, p, ServerPulse)
	srv.calls = nil

	p = reopen(p, p.cfg)
	reconcile(t, p, ServerPulse)

	assertCalls(t, srv)
	assertStatus(t, p, featureMono, active)
	assertStatus(t, p, featureNetworkSink, active)
}

// Within a session, the last state wins over onBoot.
func TestReconcile_OdioRestartKeepsTheLastState(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, true)
	reconcile(t, p, ServerPulse)
	srv.mods = slices.DeleteFunc(srv.mods, func(m *proto.GetModuleInfoReply) bool { return m.ModuleName == tcpModule })
	p.refresh()
	srv.calls = nil

	p = reopen(p, p.cfg)
	reconcile(t, p, ServerPulse)

	// zeroconf, left by the external unload, goes with the feature off
	assertCalls(t, srv, "unload 102")
	assertStatus(t, p, featureNetworkSink, disabled)
}

func TestReconcile_ConfigChangedBetweenRuns(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, true)
	reconcile(t, p, ServerPulse)
	srv.calls = nil

	cfg := processingCfg()
	cfg.Mono.OnBoot = false
	cfg.NetworkSink.Port = 4714
	p = reopen(p, cfg)
	reconcile(t, p, ServerPulse)

	args := "auth-ip-acl=127.0.0.1;192.168.1.0/24 port=4714"
	assertCalls(t, srv, "unload 101", "load "+tcpModule+" "+args)
	// 103 is the group's sink, loaded after the network sink's modules.
	assertOwned(t, p, featureNetworkSink, record{Index: 102, Name: zeroconfModule}, record{Index: 104, Name: tcpModule, Args: args})
	assertStatus(t, p, featureNetworkSink, active)
}

func TestReconcile_UnloadsFeatureRemovedFromConfig(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, false)
	reconcile(t, p, ServerPulse)
	srv.calls = nil

	cfg := processingCfg()
	cfg.Mono.Enabled = false
	p = reopen(p, cfg)
	reconcile(t, p, ServerPulse)

	// The group holds the default, so mono just unloads.
	assertCalls(t, srv, "unload 101")
	if _, ok := openLedger(p.ledger.path).features[featureMono]; ok {
		t.Error("mono still in the ledger")
	}
	want := []ProcessingFeature{
		{Name: featureNetworkSink, State: stateDisabled},
		{Name: featureMultiOutput, State: stateActive},
	}
	if got := p.state.Load(); !reflect.DeepEqual(got, want) {
		t.Errorf("state = %+v, want %v", got, want)
	}
}

func TestReconcile_UnloadsMonoWhenMasterGone(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, false)
	reconcile(t, p, ServerPulse)
	srv.sinks = []string{"mono", "alsa_output.hdmi"}
	srv.calls = nil

	cfg := processingCfg()
	cfg.Mono.Enabled = false
	p = reopen(p, cfg)
	reconcile(t, p, ServerPulse)

	assertCalls(t, srv, "unload 101")
	assertOwned(t, p, featureMono)
}

func TestReconcile_ReloadsDriftedMono(t *testing.T) {
	drifted := "master=" + hwSink + " sink_name=mono channels=2"
	srv := newFakeServer(hwSink, module(30, remapModule, drifted))
	srv.sinks = append(srv.sinks, "mono")
	srv.def = "mono"
	p := newTestProcessing(t, srv, true, false)
	p.ledger.wanted(featureMono, true)
	p.ledger.add(featureMono, record{Index: 30, Name: remapModule, Args: drifted})

	reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"default "+hwSink, "unload 30",
		"load "+remapModule+" "+monoArgs, "default mono",
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertStatus(t, p, featureMono, active)
	assertOwned(t, p, featureMono, record{Index: 101, Name: remapModule, Args: monoArgs})
}

func TestReconcile_LoadFailure(t *testing.T) {
	srv := newFakeServer(hwSink)
	srv.failLoad = map[string]error{tcpModule: errors.New("module initialization failed")}
	p := newTestProcessing(t, srv, false, true)

	reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load "+tcpModule+" "+tcpArgs,
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertStatus(t, p, featureNetworkSink, ProcessingFeature{State: stateError, Error: "module initialization failed"})
}

func TestReconcile_OptionalLoadFailureOnlyWarns(t *testing.T) {
	srv := newFakeServer(hwSink)
	srv.failLoad = map[string]error{zeroconfModule: errors.New("avahi unreachable")}
	p := newTestProcessing(t, srv, false, true)

	reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load "+tcpModule+" "+tcpArgs, "load "+zeroconfModule+" ",
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
	assertStatus(t, p, featureNetworkSink, active)
}

// A feature whose config no longer applies, here the LAN gone at a reconnect,
// keeps the modules odio loaded.
func TestReconcile_FeatureErrorLeavesModulesAlone(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, true)
	reconcile(t, p, ServerPulse)
	srv.calls = nil

	p.reconcile(ServerPulse, srv.def, hostAddrs(t, "169.254.3.4/16"))

	assertCalls(t, srv)
	assertStatus(t, p, featureNetworkSink, ProcessingFeature{State: stateError, Error: errNoLANSubnet.Error()})
	assertOwned(t, p, featureNetworkSink, record{Index: 101, Name: tcpModule, Args: tcpArgs}, record{Index: 102, Name: zeroconfModule})
}

func TestReconcile_FeatureErrorWhileDisabled(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, false)

	reconcile(t, p, ServerPipeWire)

	assertCalls(t, srv, "load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink)
	assertStatus(t, p, featureNetworkSink, disabled)
}

func TestReconcile_ListingFailure(t *testing.T) {
	srv := newFakeServer(hwSink)
	srv.failList = errors.New("connection closed")
	p := newTestProcessing(t, srv, true, true)

	if changed := reconcile(t, p, ServerPulse); changed != nil {
		t.Errorf("changed = %v, want nothing", changed)
	}
	assertCalls(t, srv)
}

func TestRefresh_ExternalUnloadTurnsOff(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, true)
	reconcile(t, p, ServerPulse)
	srv.mods = slices.DeleteFunc(srv.mods, func(m *proto.GetModuleInfoReply) bool { return m.ModuleName == tcpModule })

	changed := p.refresh()

	if want := []ProcessingFeature{{Name: featureNetworkSink, State: stateDisabled}}; !reflect.DeepEqual(changed, want) {
		t.Errorf("changed = %v, want %v", changed, want)
	}
	assertStatus(t, p, featureNetworkSink, disabled)

	// the server restarts: the toggleable features stay off (the toggle is
	// recorded), the always-on group comes back
	srv.restart()
	reconcile(t, p, ServerPulse)
	assertCalls(t, srv, "load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink)
}

func TestRefresh_MasterLossTurnsMonoOff(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, false)
	reconcile(t, p, ServerPulse)
	// the remap sink unloads itself along with its master
	srv.mods = nil

	p.refresh()

	assertStatus(t, p, featureMono, disabled)
	assertOwned(t, p, featureMono)
}

func TestRefresh_ZeroconfLossKeepsActive(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, true)
	reconcile(t, p, ServerPulse)
	srv.mods = slices.DeleteFunc(srv.mods, func(m *proto.GetModuleInfoReply) bool { return m.ModuleName == zeroconfModule })

	if changed := p.refresh(); changed != nil {
		t.Errorf("changed = %v, want nothing", changed)
	}
	assertStatus(t, p, featureNetworkSink, active)
	assertOwned(t, p, featureNetworkSink, record{Index: 101, Name: tcpModule, Args: tcpArgs})
}

func TestRefresh_LeavesErrorsAndSteadyState(t *testing.T) {
	srv := newFakeServer(hwSink)
	srv.failLoad = map[string]error{tcpModule: errors.New("module initialization failed")}
	p := newTestProcessing(t, srv, true, true)
	reconcile(t, p, ServerPulse)

	if changed := p.refresh(); changed != nil {
		t.Errorf("changed = %v, want nothing", changed)
	}
	assertStatus(t, p, featureMono, active)
	assertStatus(t, p, featureNetworkSink, ProcessingFeature{State: stateError, Error: "module initialization failed"})
}

func TestSet_TogglesOneFeature(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, false)
	reconcile(t, p, ServerPulse)

	changed, err := set(t, p, featureNetworkSink, true, ServerPulse)

	if err != nil {
		t.Fatalf("set error: %v", err)
	}
	assertCalls(t, srv,
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
		"load "+tcpModule+" "+tcpArgs, "load "+zeroconfModule+" ",
	)
	if want := []ProcessingFeature{{Name: featureNetworkSink, State: stateActive}}; !reflect.DeepEqual(changed, want) {
		t.Errorf("changed = %v, want %v", changed, want)
	}
	assertStatus(t, p, featureMono, disabled)

	// the intention sticks: a server restart brings it back
	srv.restart()
	reconcile(t, p, ServerPulse)
	assertCalls(t, srv,
		"load "+tcpModule+" "+tcpArgs, "load "+zeroconfModule+" ",
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
	)
}

// Within a session, a toggle wins over onBoot across an odio restart.
func TestSet_HoldsAcrossOdioRestart(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, true, false)
	reconcile(t, p, ServerPulse)
	if _, err := set(t, p, featureMono, false, ServerPulse); err != nil {
		t.Fatalf("set error: %v", err)
	}
	srv.calls = nil

	p = reopen(p, p.cfg)
	reconcile(t, p, ServerPulse)

	assertCalls(t, srv)
	assertStatus(t, p, featureMono, disabled)
}

func TestSet_FeatureEndingInError(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newTestProcessing(t, srv, false, false)
	reconcile(t, p, ServerPipeWire)

	_, err := set(t, p, featureNetworkSink, true, ServerPipeWire)

	if err == nil || err.Error() != errACLUnsupported.Error() {
		t.Errorf("set error = %v, want %v", err, errACLUnsupported)
	}
	assertStatus(t, p, featureNetworkSink, ProcessingFeature{State: stateError, Error: errACLUnsupported.Error()})
}

func TestSet_Errors(t *testing.T) {
	t.Run("unknown feature", func(t *testing.T) {
		p := newTestProcessing(t, newFakeServer(hwSink), false, false)
		reconcile(t, p, ServerPulse)

		var notFound *NotFoundError
		if _, err := set(t, p, "reverb", true, ServerPulse); !errors.As(err, &notFound) {
			t.Errorf("set error = %v, want a NotFoundError", err)
		}
	})
	t.Run("feature not enabled", func(t *testing.T) {
		cfg := processingCfg()
		cfg.NetworkSink.Enabled = false
		cfg.LedgerFile = ledgerPath(t)
		p := newProcessing(cfg, newFakeServer(hwSink))
		reconcile(t, p, ServerPulse)

		var notFound *NotFoundError
		if _, err := set(t, p, featureNetworkSink, true, ServerPulse); !errors.As(err, &notFound) {
			t.Errorf("set error = %v, want a NotFoundError", err)
		}
	})
	t.Run("listing failure", func(t *testing.T) {
		srv := newFakeServer(hwSink)
		p := newTestProcessing(t, srv, false, false)
		reconcile(t, p, ServerPulse)
		srv.calls = nil
		srv.failList = errors.New("connection closed")

		if _, err := set(t, p, featureMono, true, ServerPulse); err == nil {
			t.Error("set succeeded, want the listing error")
		}
		assertCalls(t, srv)
		if p.ledger.features[featureMono].Loaded {
			t.Error("mono wanted after a failed set")
		}
	})
}

func TestEnableProcessing_MonoOnCachedDefault(t *testing.T) {
	srv := newFakeServer(hwSink)
	pa := &PulseAudioBackend{events: make(chan events.Event, 2)}
	pa.outputCache.Store([]AudioOutput{{Name: "alsa_output.hdmi"}, {Name: hwSink, Default: true}})
	pa.processing = newTestProcessing(t, srv, false, false)
	reconcile(t, pa.processing, ServerPulse)
	// drain the group's own activation event
	select {
	case <-pa.events:
	default:
	}

	if err := pa.EnableProcessing("mono"); err != nil {
		t.Fatalf("EnableProcessing error: %v", err)
	}

	assertCalls(t, srv,
		"load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink,
		"load "+remapModule+" "+monoArgs, "default mono",
	)
	want := events.Event{
		Type: events.TypeAudioProcessing,
		Data: []ProcessingFeature{{Name: featureMono, State: stateActive}},
	}
	select {
	case got := <-pa.events:
		if !reflect.DeepEqual(got, want) {
			t.Errorf("event = %+v, want %+v", got, want)
		}
	default:
		t.Fatal("no event")
	}
	list, err := pa.ListProcessing()
	wantList := []ProcessingFeature{{Name: featureMono, State: stateActive}, {Name: featureNetworkSink, State: stateDisabled}}
	if err != nil || !reflect.DeepEqual(list, wantList) {
		t.Errorf("ListProcessing = %v, %v; want %v", list, err, wantList)
	}
}

func TestProcessing_Disabled(t *testing.T) {
	pa := &PulseAudioBackend{}

	var disabled *DisabledError
	if err := pa.EnableProcessing("mono"); !errors.As(err, &disabled) {
		t.Errorf("EnableProcessing error = %v, want a DisabledError", err)
	}
	if _, err := pa.ListProcessing(); !errors.As(err, &disabled) {
		t.Errorf("ListProcessing error = %v, want a DisabledError", err)
	}
}

// multiMembers is the group as the tests configure it: the collector's feed,
// the DAC and the Bluetooth output.
func multiMembers() []MultiOutputMember {
	return []MultiOutputMember{
		{Sink: "snapin", DelayMs: 0},
		{Sink: analogSinkName, DelayMs: 150},
		{Sink: btSinkName, DelayMs: 100},
	}
}

// newMultiProcessing is processing with every toggle off and the group seeded
// with multiMembers, as the UI's checks would leave it.
func newMultiProcessing(t *testing.T, srv moduleServer) *processing {
	t.Helper()
	cfg := processingCfg()
	cfg.Mono.Enabled = false
	cfg.NetworkSink.Enabled = false
	cfg.LedgerFile = ledgerPath(t)
	cfg.MultiStateFile = statePath(t)
	saveMultiState(cfg.MultiStateFile, multiMembers())
	return newProcessing(cfg, srv)
}

const (
	analogSinkName = "alsa_output.pci-0000_00_10.0.analog-stereo"
	btSinkName     = "bluez_sink.00_11_22_33_44_55.a2dp_sink"

	nullSinkArgs = "sink_name=" + multiSink + " sink_properties=device.description=Multi-output"
)

func multiLoopArgs(sink, delay string) string {
	return "latency_msec=" + delay +
		" sink=" + sink +
		` sink_input_properties="media.name=Multi-out:` + sink +
		" media.role=music" +
		" module-stream-restore.id=sink-input-by-application-name:odio-multi-" + sink +
		`" source=` + multiSink + ".monitor"
}

func TestReconcile_LoadsMultiOutputGroup(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newMultiProcessing(t, srv)

	changed := reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load "+nullSinkModule+" "+nullSinkArgs,
		"default "+multiSink,
		"load "+loopModule+" "+multiLoopArgs("snapin", "1"),
		"load "+loopModule+" "+multiLoopArgs(analogSinkName, "150"),
		"load "+loopModule+" "+multiLoopArgs(btSinkName, "100"),
	)
	if want := []ProcessingFeature{{Name: featureMultiOutput, State: stateActive}}; !reflect.DeepEqual(changed, want) {
		t.Errorf("changed = %v, want %v", changed, want)
	}
	assertStatus(t, p, featureMultiOutput, active)
	// recorded as on: the ledger never reads "off" for an always-on feature
	if e := openLedger(p.ledger.path).features[featureMultiOutput]; e == nil || !e.Loaded {
		t.Errorf("ledger entry = %+v, want loaded=true", e)
	}
	if srv.def != multiSink {
		t.Errorf("default sink = %s, want %s", srv.def, multiSink)
	}
	if again := reconcile(t, p, ServerPulse); again != nil {
		t.Errorf("second reconcile changed %v, want nothing", again)
	}
}

// An output that is away fails its optional loopback; the group plays on the
// outputs that are there.
func TestReconcile_MultiOutputMissingOutputOnlyWarns(t *testing.T) {
	srv := newFakeServer(hwSink)
	srv.failLoad = map[string]error{loopModule: errors.New("no such entity")}
	p := newMultiProcessing(t, srv)

	reconcile(t, p, ServerPulse)

	assertStatus(t, p, featureMultiOutput, active)
}

// A loopback unloaded by someone else does not turn the group off: it is
// optional, and the next reconcile loads it again.
func TestReconcile_MultiOutputLoopbackComesBack(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newMultiProcessing(t, srv)
	reconcile(t, p, ServerPulse)
	// the Bluetooth sink went away with its loopback
	srv.mods = slices.DeleteFunc(srv.mods, func(m *proto.GetModuleInfoReply) bool {
		return m.ModuleName == loopModule && m.ModuleArgs == multiLoopArgs(btSinkName, "100")
	})
	srv.calls = nil

	if changed := p.refresh(); changed != nil {
		t.Errorf("refresh changed %v, want nothing for an optional loss", changed)
	}
	assertStatus(t, p, featureMultiOutput, active)

	reconcile(t, p, ServerPulse)
	assertCalls(t, srv, "load "+loopModule+" "+multiLoopArgs(btSinkName, "100"))
	assertStatus(t, p, featureMultiOutput, active)
}

// Losing the required null sink turns the group off; a server restart, where
// reconcile runs before anyone reports the loss, brings the whole group back.
func TestReconcile_MultiOutputAfterServerRestart(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newMultiProcessing(t, srv)
	reconcile(t, p, ServerPulse)
	srv.restart()
	srv.calls = nil

	reconcile(t, p, ServerPulse)

	assertCalls(t, srv,
		"load "+nullSinkModule+" "+nullSinkArgs,
		"default "+multiSink,
		"load "+loopModule+" "+multiLoopArgs("snapin", "1"),
		"load "+loopModule+" "+multiLoopArgs(analogSinkName, "150"),
		"load "+loopModule+" "+multiLoopArgs(btSinkName, "100"),
	)
	assertStatus(t, p, featureMultiOutput, active)
}

// An external unload of the group's sink is not a turn-off: refresh leaves
// the always-on group wanted, and the reconcile that follows reloads it.
func TestRefresh_MultiOutputNullSinkLossReloads(t *testing.T) {
	srv := newFakeServer(hwSink)
	p := newMultiProcessing(t, srv)
	reconcile(t, p, ServerPulse)
	srv.mods = slices.DeleteFunc(srv.mods, func(m *proto.GetModuleInfoReply) bool {
		return m.ModuleName == nullSinkModule
	})
	srv.calls = nil

	if changed := p.refresh(); changed != nil {
		t.Errorf("refresh changed = %v, want nothing for the always-on group", changed)
	}
	assertStatus(t, p, featureMultiOutput, active)

	reconcile(t, p, ServerPulse)
	assertCalls(t, srv, "load "+nullSinkModule+" "+nullSinkArgs, "default "+multiSink)
	assertStatus(t, p, featureMultiOutput, active)
}

// The group has no toggle: its outputs are checked in and out instead.
func TestSet_MultiOutputHasNoToggle(t *testing.T) {
	p := newMultiProcessing(t, newFakeServer(hwSink))

	var notFound *NotFoundError
	if _, err := set(t, p, featureMultiOutput, false, ServerPulse); !errors.As(err, &notFound) {
		t.Errorf("set error = %v, want a NotFoundError", err)
	}
}

// The membership operations: checking outputs in and out, moving delays, and
// the rejections they must not turn into UI errors.
func TestMultiOutput_MembershipOperations(t *testing.T) {
	srv := newFakeServer(hwSink)
	pa := &PulseAudioBackend{events: make(chan events.Event, 16), kind: ServerPulse}
	pa.outputCache.Store([]AudioOutput{
		{Name: "snapin", Description: "MultiRoom"},
		{Name: analogSinkName, Description: "Built-in Audio Analog Stereo"},
		{Name: hwSink, Default: true},
	})
	pa.processing = newMultiProcessing(t, srv)

	members := func() []MultiOutputMember {
		t.Helper()
		info, err := pa.GetMultiOutput()
		if err != nil {
			t.Fatalf("GetMultiOutput error: %v", err)
		}
		return info.Outputs
	}

	// uncheck: the Bluetooth output leaves, the rest stay
	if err := pa.DisableMultiOutput(btSinkName); err != nil {
		t.Fatalf("DisableMultiOutput error: %v", err)
	}
	if got := len(members()); got != 2 {
		t.Errorf("members = %v, want 2", members())
	}
	// unchecking it again is a no-op, never an error for the UI
	if err := pa.DisableMultiOutput(btSinkName); err != nil {
		t.Errorf("second DisableMultiOutput error: %v", err)
	}

	// a checked output's delay moves
	if err := pa.SetMultiOutputDelay(analogSinkName, 175); err != nil {
		t.Fatalf("SetMultiOutputDelay error: %v", err)
	}
	if m := members(); m[1].DelayMs != 175 || m[1].Sink != analogSinkName {
		t.Errorf("member = %+v, want the analog output at 175", m[1])
	}

	// a delay on an output that is not in is a 404 for the API
	var notFound *NotFoundError
	if err := pa.SetMultiOutputDelay(btSinkName, 100); !errors.As(err, &notFound) {
		t.Errorf("SetMultiOutputDelay error = %v, want a NotFoundError", err)
	}

	// checking in takes the label from the output list
	if err := pa.EnableMultiOutput(analogSinkName, 40); err != nil {
		t.Fatalf("EnableMultiOutput error: %v", err)
	}
	m := members()
	if len(m) != 2 {
		t.Fatalf("members = %v, want still 2 after a re-check", m)
	}
	if m[1].DelayMs != 40 || m[1].Description != "Built-in Audio Analog Stereo" {
		t.Errorf("member = %+v, want delay 40 with its label", m[1])
	}

	// an output not in the list joins anyway: it is away, grey until then
	if err := pa.EnableMultiOutput("hdmi_out", 30); err != nil {
		t.Fatalf("EnableMultiOutput error: %v", err)
	}
	if m = members(); len(m) != 3 || m[2].Sink != "hdmi_out" || m[2].DelayMs != 30 {
		t.Errorf("members = %v, want hdmi_out at 30", m)
	}

	// validation failures are rejections, not server faults
	var validErr *ValidationError
	if err := pa.EnableMultiOutput("", 0); !errors.As(err, &validErr) {
		t.Errorf("empty sink error = %v, want a ValidationError", err)
	}
	if err := pa.EnableMultiOutput(multiSink, 0); !errors.As(err, &validErr) {
		t.Errorf("self-check error = %v, want a ValidationError", err)
	}
	if err := pa.EnableMultiOutput("tv", maxMultiDelayMs+1); !errors.As(err, &validErr) {
		t.Errorf("delay range error = %v, want a ValidationError", err)
	}
}
