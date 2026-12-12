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
