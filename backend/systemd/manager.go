package systemd

import (
	"context"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
)

func newManager(ctx context.Context, client *dbusx.Client, dest string) *manager {
	return &manager{ctx: ctx, client: client, dest: dest, jobs: make(map[dbusx.ObjectPath]chan struct{})}
}

func (m *manager) object() dbusx.Object {
	return m.client.Object(m.dest, SYSTEMD_PATH)
}

func (m *manager) unit(name string) dbusx.Object {
	return m.client.Object(m.dest, unitPath(name))
}

func (m *manager) listUnits(names []string) ([]unitStatus, error) {
	var units []unitStatus
	err := m.object().Store(&units, SYSTEMD_METHOD_LIST_UNITS_BY_NAMES, names)
	return units, err
}

// watchJobs subscribes to JobRemoved, which runJob waits on.
func (m *manager) watchJobs() error {
	sub, err := m.client.Subscribe(m.jobRemoved, dbusx.Match{
		Sender:    m.dest,
		Path:      SYSTEMD_PATH,
		Interface: SYSTEMD_MANAGER_IFACE,
		Member:    "JobRemoved",
	})
	if err != nil {
		return err
	}
	m.sub = sub
	return nil
}

func (m *manager) jobRemoved(sig *dbusx.Signal) {
	job, ok := dbusx.Arg[dbusx.ObjectPath](sig, 1)
	if !ok {
		return
	}
	m.jobsMu.Lock()
	done, ok := m.jobs[job]
	delete(m.jobs, job)
	m.jobsMu.Unlock()
	if ok {
		close(done)
	}
}

// runJob calls a Manager method that enqueues a job and waits until systemd
// removes it. The lock spans the call so that a JobRemoved delivered before
// the reply still finds the job registered.
func (m *manager) runJob(method string, args ...any) error {
	done := make(chan struct{})
	var job dbusx.ObjectPath
	m.jobsMu.Lock()
	err := m.object().Store(&job, method, args...)
	if err == nil {
		m.jobs[job] = done
	}
	m.jobsMu.Unlock()
	if err != nil {
		return err
	}

	select {
	case <-done:
		return nil
	case <-m.ctx.Done():
		m.jobsMu.Lock()
		delete(m.jobs, job)
		m.jobsMu.Unlock()
		return m.ctx.Err()
	}
}

func (m *manager) start(name string) error {
	return m.runJob(SYSTEMD_METHOD_START_UNIT, name, "replace")
}

// trigger enqueues a start job without awaiting it; callers observe
// completion through service.updated events.
func (m *manager) trigger(name string) error {
	return m.object().Call(SYSTEMD_METHOD_START_UNIT, name, "replace")
}

func (m *manager) stop(name string) error {
	return m.runJob(SYSTEMD_METHOD_STOP_UNIT, name, "replace")
}

func (m *manager) restart(name string) error {
	return m.runJob(SYSTEMD_METHOD_RESTART_UNIT, name, "replace")
}

func (m *manager) enable(name string) error {
	if err := m.object().Call(SYSTEMD_METHOD_ENABLE_UNIT_FILES, []string{name}, false, true); err != nil {
		return err
	}
	if err := m.object().Call(SYSTEMD_METHOD_RELOAD); err != nil {
		return err
	}
	return m.start(name)
}

// disable stops the unit last, so the state read on its stop is disabled.
func (m *manager) disable(name string) error {
	if err := m.object().Call(SYSTEMD_METHOD_DISABLE_UNIT_FILES, []string{name}, false); err != nil {
		return err
	}
	if err := m.object().Call(SYSTEMD_METHOD_RELOAD); err != nil {
		return err
	}
	return m.stop(name)
}

// close stops waiting on jobs and fails the manager's calls in flight.
func (m *manager) close() {
	if m.sub != nil {
		m.sub.Close()
	}
	m.client.Close()
}
