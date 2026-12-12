package dbusx

import (
	"context"
	"errors"
	"sync"

	"github.com/godbus/dbus/v5"
)

// router is the connection's signal handler: it hands each signal to the
// subscriptions whose Match selects it, instead of godbus' default of copying
// every signal to every listener.
type router struct {
	mu   sync.RWMutex
	subs []*Subscription
}

// DeliverSignal runs on the connection's read loop and must never block:
// handlers make D-Bus calls whose replies arrive through that same loop.
func (r *router) DeliverSignal(iface, member string, sig *dbus.Signal) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, s := range r.subs {
		if s.wants(iface, member, sig) {
			s.push(sig)
		}
	}
}

func (r *router) subscribe(handler func(*dbus.Signal), matches []Match) *Subscription {
	s := &Subscription{
		router:  r,
		matches: matches,
		handler: handler,
		in:      make(chan *dbus.Signal),
		done:    make(chan struct{}),
	}
	r.mu.Lock()
	r.subs = append(r.subs, s)
	r.mu.Unlock()

	out := make(chan *dbus.Signal)
	s.wg.Add(2)
	go s.pump(out)
	go s.run(out)
	return s
}

func (r *router) remove(s *Subscription) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, sub := range r.subs {
		if sub == s {
			r.subs = append(r.subs[:i:i], r.subs[i+1:]...)
			return
		}
	}
}

// Subscription delivers its signals to one handler, one at a time and in
// arrival order.
type Subscription struct {
	router  *router
	client  *Client
	matches []Match
	// registered are the matches added on the bus, to remove on Close.
	registered []Match
	handler    func(*dbus.Signal)

	in        chan *dbus.Signal
	done      chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

func (s *Subscription) wants(iface, member string, sig *dbus.Signal) bool {
	for _, m := range s.matches {
		if m.matches(iface, member, sig) {
			return true
		}
	}
	return false
}

func (s *Subscription) push(sig *dbus.Signal) {
	select {
	case s.in <- sig:
	case <-s.done:
	}
}

// pump queues signals without bound between the read loop and the handler, so
// push returns at once however long the handler takes.
func (s *Subscription) pump(out chan<- *dbus.Signal) {
	defer s.wg.Done()
	var pending []*dbus.Signal
	for {
		// A nil send channel disables its case while nothing is pending.
		var send chan<- *dbus.Signal
		var next *dbus.Signal
		if len(pending) > 0 {
			send, next = out, pending[0]
		}
		select {
		case sig := <-s.in:
			pending = append(pending, sig)
		case send <- next:
			pending[0] = nil
			pending = pending[1:]
		case <-s.done:
			return
		}
	}
}

func (s *Subscription) run(out <-chan *dbus.Signal) {
	defer s.wg.Done()
	for {
		select {
		case <-s.done:
			return
		case sig := <-out:
			// select picks at random when both are ready; Close wins.
			select {
			case <-s.done:
				return
			default:
			}
			s.handler(sig)
		}
	}
}

// Close stops delivery and waits for the handler in flight, so no handler runs
// once it returns. It must not be called from the handler itself.
func (s *Subscription) Close() {
	s.closeOnce.Do(func() {
		s.router.remove(s)
		close(s.done)
		s.wg.Wait()
		for _, m := range s.registered {
			_ = s.client.removeMatch(m)
		}
	})
}

// Subscribe registers matches on the bus and runs handler for every signal
// one of them selects.
func (c *Client) Subscribe(handler func(*dbus.Signal), matches ...Match) (*Subscription, error) {
	// Routed before the bus is asked, so no signal slips in between.
	s := c.bus.router.subscribe(handler, matches)
	s.client = c
	for _, m := range matches {
		if err := c.addMatch(m); err != nil {
			s.Close()
			return nil, err
		}
		s.registered = append(s.registered, m)
	}
	return s, nil
}

func (c *Client) addMatch(m Match) error {
	ctx, cancel := context.WithTimeout(c.ctx, c.timeout)
	defer cancel()
	return timeoutErr(c.bus.conn.AddMatchSignalContext(ctx, m.options()...))
}

// removeMatch ignores the client's Close: the rule lives on the shared
// connection and has to go even when the backend is shutting down.
func (c *Client) removeMatch(m Match) error {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()
	return timeoutErr(c.bus.conn.RemoveMatchSignalContext(ctx, m.options()...))
}

func timeoutErr(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &TimeoutError{}
	}
	return err
}
