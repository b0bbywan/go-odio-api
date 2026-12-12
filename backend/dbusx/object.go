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

func (o Object) Call(method string, args ...any) error {
	return o.call(o.timeout, method, args...).Err
}

// CallTimeout overrides the client timeout for calls known to be slow.
func (o Object) CallTimeout(timeout time.Duration, method string, args ...any) error {
	return o.call(timeout, method, args...).Err
}

// Store calls method and stores its single reply value in dest.
func (o Object) Store(dest any, method string, args ...any) error {
	return o.call(o.timeout, method, args...).Store(dest)
}

func (o Object) call(timeout time.Duration, method string, args ...any) *dbus.Call {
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
	if err := o.Store(&v, PropertiesInterface+".Get", iface, prop); err != nil {
		return dbus.Variant{}, err
	}
	return v, nil
}

func (o Object) Set(iface, prop string, value any) error {
	return o.Call(PropertiesInterface+".Set", iface, prop, dbus.MakeVariant(value))
}

func (o Object) GetAll(iface string) (map[string]dbus.Variant, error) {
	var props map[string]dbus.Variant
	if err := o.Store(&props, PropertiesInterface+".GetAll", iface); err != nil {
		return nil, err
	}
	return props, nil
}
