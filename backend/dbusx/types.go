package dbusx

import (
	"context"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Bus is one connection to a message bus, shared by every backend that talks
// to that bus.
type Bus struct {
	conn   *dbus.Conn
	router *router
}

// Client is a backend's view of a shared Bus, carrying that backend's call
// timeout.
type Client struct {
	bus     *Bus
	timeout time.Duration
	ctx     context.Context
	cancel  context.CancelFunc
}

// Object only offers deadline-bound calls. The deadline must be on the call
// itself: a plain Call blocks until a reply, and some peers (Kodi) never reply
// to interfaces they don't implement, which freezes the caller until the peer
// leaves the bus.
type Object struct {
	obj     dbus.BusObject
	ctx     context.Context
	timeout time.Duration
}

// The godbus types backends handle, so they only import dbusx.
type (
	ObjectPath = dbus.ObjectPath
	Variant    = dbus.Variant
	Signal     = dbus.Signal
	Error      = dbus.Error
)

func MakeVariant(v any) Variant {
	return dbus.MakeVariant(v)
}

// Match selects signals, both as the rule registered on the bus and as the
// filter routing a received signal to its subscriber, so the two cannot drift.
// Empty fields match anything.
//
// Sender is only enforced by the bus: signals carry the sender's unique name,
// which can't be compared to a well-known one here. On a shared connection a
// Match therefore has to tell its signals apart by its other fields.
type Match struct {
	Sender        string
	Interface     string
	Member        string
	Path          dbus.ObjectPath
	PathNamespace dbus.ObjectPath
	Arg0          string
	Arg0Namespace string
}

// router is the connection's signal handler: it hands each signal to the
// subscriptions whose Match selects it, instead of godbus' default of copying
// every signal to every listener.
type router struct {
	mu   sync.RWMutex
	subs []*Subscription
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

// Buses holds the process' connection to each message bus. A bus is only
// connected to once a backend asks for it. The zero value is ready to use.
type Buses struct {
	mu      sync.Mutex
	system  *Bus
	session *Bus
}
