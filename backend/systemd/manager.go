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

// close stops waiting on jobs and fails the manager's calls in flight.
func (m *manager) close() {
	if m.sub != nil {
		m.sub.Close()
	}
	m.client.Close()
}
