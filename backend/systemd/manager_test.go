package systemd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
)

// fakeManager answers StartUnit with job, announcing removed as JobRemoved
// before the reply goes out.
type fakeManager struct {
	conn    *dbus.Conn
	job     dbus.ObjectPath
	removed dbus.ObjectPath
}

func (f *fakeManager) StartUnit(name, mode string) (dbus.ObjectPath, *dbus.Error) {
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
