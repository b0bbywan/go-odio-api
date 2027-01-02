package systemd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/config"
	"github.com/b0bbywan/go-odio-api/events"
)

// fakeManager answers StartUnit with job, announcing removed as JobRemoved
// before the reply goes out, and lists units. The unit methods hand their name
// and unit to jobs, when set.
type fakeManager struct {
	conn    *dbus.Conn
	job     dbus.ObjectPath
	removed dbus.ObjectPath
	units   []unitStatus
	jobs    chan string
	file    *unitFile
}

func (f *fakeManager) ListUnitsByNames(names []string) ([]unitStatus, *dbus.Error) {
	return f.units, nil
}

// fakeUnit serves a unit's properties.
type fakeUnit map[string]dbus.Variant

func (u fakeUnit) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	v, ok := u[prop]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(errors.New("unknown property " + prop))
	}
	return v, nil
}

func exportUnit(t *testing.T, fake *fakeManager, name string, props fakeUnit) {
	t.Helper()
	if err := fake.conn.Export(props, unitPath(name), dbusx.DBUS_PROP_IFACE); err != nil {
		t.Fatalf("Export %s: %v", name, err)
	}
}

func (f *fakeManager) StartUnit(name, mode string) (dbus.ObjectPath, *dbus.Error) {
	return f.enqueue("StartUnit", name)
}

func (f *fakeManager) StopUnit(name, mode string) (dbus.ObjectPath, *dbus.Error) {
	return f.enqueue("StopUnit", name)
}

func (f *fakeManager) RestartUnit(name, mode string) (dbus.ObjectPath, *dbus.Error) {
	return f.enqueue("RestartUnit", name)
}

func (f *fakeManager) enqueue(method, name string) (dbus.ObjectPath, *dbus.Error) {
	if f.jobs != nil {
		f.jobs <- method + " " + name
	}
	if f.removed != "" {
		if err := f.conn.Emit(SYSTEMD_PATH, SYSTEMD_MANAGER_IFACE+".JobRemoved", uint32(1), f.removed, name, "done"); err != nil {
			return "", dbus.MakeFailedError(err)
		}
	}
	return f.job, nil
}

// exportManager serves fake as a Manager on the session bus under its own
// name, and returns a manager talking to it. Skips without a session bus.
func exportManager(t *testing.T, ctx context.Context, fake *fakeManager) *manager {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	fake.conn = conn
	if err := conn.Export(fake, SYSTEMD_PATH, SYSTEMD_MANAGER_IFACE); err != nil {
		t.Fatalf("Export: %v", err)
	}
	name := fmt.Sprintf("odio.test.systemd.p%d_%d", os.Getpid(), time.Now().UnixNano())
	if reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s) = %v, %v", name, reply, err)
	}

	bus, err := dbusx.ConnectSession()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = bus.Close() })
	m := newManager(ctx, bus.Client(time.Second), name)
	if err := m.watchJobs(); err != nil {
		t.Fatalf("watchJobs: %v", err)
	}
	t.Cleanup(m.close)
	return m
}

func TestRunJobSeesRemovalBeforeReply(t *testing.T) {
	job := dbus.ObjectPath("/org/freedesktop/systemd1/job/1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	m := exportManager(t, ctx, &fakeManager{job: job, removed: job})

	if err := m.runJob(SYSTEMD_METHOD_START_UNIT, "test.service", "replace"); err != nil {
		t.Fatalf("runJob = %v, want the job seen removed", err)
	}
}

func TestRunJobWaitsForItsOwnJob(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	m := exportManager(t, ctx, &fakeManager{
		job:     "/org/freedesktop/systemd1/job/1",
		removed: "/org/freedesktop/systemd1/job/2",
	})

	if err := m.runJob(SYSTEMD_METHOD_START_UNIT, "test.service", "replace"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("runJob = %v, want DeadlineExceeded: another job's removal must not end the wait", err)
	}
	m.jobsMu.Lock()
	defer m.jobsMu.Unlock()
	if len(m.jobs) != 0 {
		t.Errorf("%d jobs still registered after giving up", len(m.jobs))
	}
}

func TestListServicesThroughManager(t *testing.T) {
	fake := &fakeManager{units: []unitStatus{
		{Name: "mpd.service", Description: "Music Player Daemon", LoadState: "loaded", ActiveState: "active", SubState: "running", Path: unitPath("mpd.service"), JobPath: "/"},
		{Name: "gone.service", LoadState: "not-found", Path: unitPath("gone.service"), JobPath: "/"},
	}}
	m := exportManager(t, context.Background(), fake)
	exportUnit(t, fake, "mpd.service", fakeUnit{
		"UnitFileState": dbus.MakeVariant("enabled"),
	})

	s := &SystemdBackend{
		userManager: m,
		config:      &config.SystemdConfig{UserServices: []config.SystemdService{{Name: "mpd.service", URL: ":8080"}, {Name: "gone.service"}}},
	}
	got, err := s.listServices(ScopeUser)
	if err != nil {
		t.Fatalf("listServices: %v", err)
	}
	want := []Service{{
		Name: "mpd.service", Scope: ScopeUser, ActiveState: "active", Running: true,
		Enabled: true, Exists: true, Description: "Music Player Daemon", URL: ":8080",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listServices =\n%+v\nwant\n%+v", got, want)
	}
}

func TestRefreshServiceThroughManager(t *testing.T) {
	fake := &fakeManager{units: []unitStatus{
		{Name: "mpd.service", Description: "Music Player Daemon", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Path: unitPath("mpd.service"), JobPath: "/"},
	}}
	m := exportManager(t, context.Background(), fake)
	exportUnit(t, fake, "mpd.service", fakeUnit{
		"UnitFileState": dbus.MakeVariant("disabled"),
	})

	s := &SystemdBackend{
		userManager: m,
		config:      &config.SystemdConfig{UserServices: []config.SystemdService{{Name: "mpd.service", URL: ":8080"}}},
	}
	got, err := s.RefreshService("mpd.service", ScopeUser)
	if err != nil {
		t.Fatalf("RefreshService: %v", err)
	}
	want := Service{
		Name: "mpd.service", Scope: ScopeUser, ActiveState: "inactive",
		Exists: true, Description: "Music Player Daemon", URL: ":8080",
	}
	if *got != want {
		t.Errorf("RefreshService = %+v, want %+v", *got, want)
	}
}

func TestRefreshServiceMarksAMissingUnit(t *testing.T) {
	fake := &fakeManager{units: []unitStatus{
		{Name: "mpd.service", LoadState: "not-found", ActiveState: "inactive", SubState: "dead", Path: unitPath("mpd.service"), JobPath: "/"},
	}}
	m := exportManager(t, context.Background(), fake)

	s := &SystemdBackend{
		userManager: m,
		config:      &config.SystemdConfig{UserServices: []config.SystemdService{{Name: "mpd.service", URL: ":8080"}}},
	}
	s.cache.Store([]Service{{Name: "mpd.service", Scope: ScopeUser, ActiveState: "active", Running: true, Enabled: true, Exists: true}})

	got, err := s.RefreshService("mpd.service", ScopeUser)
	if err != nil {
		t.Fatalf("RefreshService: %v", err)
	}
	want := Service{Name: "mpd.service", Scope: ScopeUser, URL: ":8080"}
	if *got != want {
		t.Errorf("RefreshService = %+v, want %+v", *got, want)
	}
	if cached, ok := s.GetService("mpd.service", ScopeUser); !ok || *cached != want {
		t.Errorf("cached = %+v, %v, want %+v", cached, ok, want)
	}
}

func TestStartServiceSendsTheEscapedName(t *testing.T) {
	const unit = `pw-vol@Sendspin:\x2b10\x25.service`
	job := dbus.ObjectPath("/org/freedesktop/systemd1/job/1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	fake := &fakeManager{job: job, removed: job, jobs: make(chan string, 1)}
	s := &SystemdBackend{
		userManager: exportManager(t, ctx, fake),
		config:      &config.SystemdConfig{UserServices: []config.SystemdService{{Name: unit}}},
	}

	if err := s.StartService(unit, ScopeUser); err != nil {
		t.Fatalf("StartService: %v", err)
	}
	if got, want := <-fake.jobs, "StartUnit "+unit; got != want {
		t.Errorf("job = %q, want %q", got, want)
	}
}

func TestUnitActionsReachTheManager(t *testing.T) {
	tests := []struct {
		name string
		act  func(s *SystemdBackend) error
		want string
	}{
		{"start service", func(s *SystemdBackend) error { return s.StartService("mpd.service", ScopeUser) }, "StartUnit mpd.service"},
		{"stop service", func(s *SystemdBackend) error { return s.StopService("mpd.service", ScopeUser) }, "StopUnit mpd.service"},
		{"restart service", func(s *SystemdBackend) error { return s.RestartService("mpd.service", ScopeUser) }, "RestartUnit mpd.service"},
		{"start user unit", func(s *SystemdBackend) error { return s.StartUserUnit("mpd.service") }, "StartUnit mpd.service"},
		{"start internal user unit", func(s *SystemdBackend) error { return s.StartUserUnit("upgrade.service") }, "StartUnit upgrade.service"},
		{"stop internal user unit", func(s *SystemdBackend) error { return s.StopUserUnit("upgrade.service") }, "StopUnit upgrade.service"},
		{"restart internal user unit", func(s *SystemdBackend) error { return s.RestartUserUnit("upgrade.service") }, "RestartUnit upgrade.service"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := dbus.ObjectPath("/org/freedesktop/systemd1/job/1")
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			fake := &fakeManager{job: job, removed: job, jobs: make(chan string, 1)}
			s := &SystemdBackend{
				userManager: exportManager(t, ctx, fake),
				config: &config.SystemdConfig{UserServices: []config.SystemdService{
					{Name: "mpd.service"},
					{Name: "upgrade.service", Internal: true},
				}},
			}

			if err := tt.act(s); err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			if got := <-fake.jobs; got != tt.want {
				t.Errorf("job = %q, want %q", got, tt.want)
			}
		})
	}
}

// unitFile serves a unit's UnitFileState, set by Enable/DisableUnitFiles.
type unitFile struct {
	mu    sync.Mutex
	state string
}

func (u *unitFile) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return dbus.MakeVariant(u.state), nil
}

func (u *unitFile) set(state string) {
	u.mu.Lock()
	u.state = state
	u.mu.Unlock()
}

func (f *fakeManager) EnableUnitFiles(files []string, runtime, force bool) *dbus.Error {
	f.file.set("enabled")
	return nil
}

func (f *fakeManager) DisableUnitFiles(files []string, runtime bool) *dbus.Error {
	f.file.set("disabled")
	return nil
}

func (f *fakeManager) Reload() *dbus.Error { return nil }

// Enable and disable report the new unit file state, even when the start or
// stop that comes with it changes nothing and so raises no event.
func TestUnitFileChangeIsReported(t *testing.T) {
	for _, tc := range []struct {
		name string
		from string
		want bool
		act  func(*SystemdBackend, string, UnitScope) error
	}{
		{"disable", "enabled", false, (*SystemdBackend).DisableService},
		{"enable", "disabled", true, (*SystemdBackend).EnableService},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := dbus.ObjectPath("/org/freedesktop/systemd1/job/1")
			file := &unitFile{state: tc.from}
			fake := &fakeManager{job: job, removed: job, file: file, units: []unitStatus{
				{Name: "mpd.service", LoadState: "loaded", ActiveState: "inactive", SubState: "dead", Path: unitPath("mpd.service"), JobPath: "/"},
			}}
			m := exportManager(t, context.Background(), fake)
			if err := fake.conn.Export(file, unitPath("mpd.service"), dbusx.DBUS_PROP_IFACE); err != nil {
				t.Fatalf("Export: %v", err)
			}

			s := &SystemdBackend{
				userManager: m,
				config:      &config.SystemdConfig{UserServices: []config.SystemdService{{Name: "mpd.service"}}},
				events:      make(chan events.Event, 1),
			}
			s.cache.Store([]Service{{Name: "mpd.service", Scope: ScopeUser, ActiveState: "inactive", Enabled: !tc.want, Exists: true}})

			if err := tc.act(s, "mpd.service", ScopeUser); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if cached, ok := s.GetService("mpd.service", ScopeUser); !ok || cached.Enabled != tc.want {
				t.Errorf("cached = %+v, %v, want Enabled=%v", cached, ok, tc.want)
			}
			select {
			case e := <-s.events:
				if svc, ok := e.Data.(Service); e.Type != events.TypeServiceUpdated || !ok || svc.Enabled != tc.want {
					t.Errorf("event = %s %+v, want %s with Enabled=%v", e.Type, e.Data, events.TypeServiceUpdated, tc.want)
				}
			default:
				t.Errorf("no %s event", events.TypeServiceUpdated)
			}
		})
	}
}
