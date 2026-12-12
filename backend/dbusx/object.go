package dbusx

import (
	"context"
	"errors"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	busInterface = "org.freedesktop.DBus"

	PropertiesInterface = busInterface + ".Properties"
)

type TimeoutError struct{}

func (e *TimeoutError) Error() string {
	return "D-Bus call timeout"
}

// Object only offers deadline-bound calls. The deadline must be on the call
// itself: a plain Call blocks until a reply, and some peers (Kodi) never reply
// to interfaces they don't implement, which freezes the caller until the peer
// leaves the bus.
type Object struct {
	obj     dbus.BusObject
	timeout time.Duration
}

func (o Object) Call(method string, args ...any) *dbus.Call {
	return o.CallTimeout(o.timeout, method, args...)
}

// CallTimeout overrides the client timeout for calls known to be slow.
func (o Object) CallTimeout(timeout time.Duration, method string, args ...any) *dbus.Call {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := o.obj.CallWithContext(ctx, method, 0, args...)
	if errors.Is(c.Err, context.DeadlineExceeded) {
		c.Err = &TimeoutError{}
	}
	return c
}

func (o Object) Get(iface, prop string) (dbus.Variant, error) {
	var v dbus.Variant
	if err := o.Call(PropertiesInterface+".Get", iface, prop).Store(&v); err != nil {
		return dbus.Variant{}, err
	}
	return v, nil
}

func (o Object) Set(iface, prop string, value any) error {
	return o.Call(PropertiesInterface+".Set", iface, prop, dbus.MakeVariant(value)).Err
}

func (o Object) GetAll(iface string) (map[string]dbus.Variant, error) {
	var props map[string]dbus.Variant
	if err := o.Call(PropertiesInterface+".GetAll", iface).Store(&props); err != nil {
		return nil, err
	}
	return props, nil
}
