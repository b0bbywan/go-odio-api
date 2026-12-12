package dbusx

import (
	"time"

	"github.com/godbus/dbus/v5"
)

// Bus is one connection to a message bus, shared by every backend that talks
// to that bus.
type Bus struct {
	conn *dbus.Conn
}

// Client is a backend's view of a shared Bus, carrying that backend's call
// timeout.
type Client struct {
	bus     *Bus
	timeout time.Duration
}

// Object only offers deadline-bound calls. The deadline must be on the call
// itself: a plain Call blocks until a reply, and some peers (Kodi) never reply
// to interfaces they don't implement, which freezes the caller until the peer
// leaves the bus.
type Object struct {
	obj     dbus.BusObject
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
