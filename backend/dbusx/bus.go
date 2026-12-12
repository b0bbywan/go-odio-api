package dbusx

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

func ConnectSystem() (*Bus, error) {
	return connect(dbus.ConnectSystemBus)
}

func ConnectSession() (*Bus, error) {
	return connect(dbus.ConnectSessionBus)
}

func connect(dial func(...dbus.ConnOption) (*dbus.Conn, error)) (*Bus, error) {
	r := &router{}
	conn, err := dial(dbus.WithSignalHandler(r))
	if err != nil {
		return nil, err
	}
	return &Bus{conn: conn, router: r}, nil
}

func (b *Bus) Close() error {
	return b.conn.Close()
}

func (b *Bus) Client(timeout time.Duration) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{bus: b, timeout: timeout, ctx: ctx, cancel: cancel}
}

// Close fails the client's calls, in flight and to come, so a backend shutting
// down doesn't wait out their deadlines. The shared connection stays open.
func (c *Client) Close() {
	c.cancel()
}

func (c *Client) Object(dest string, path dbus.ObjectPath) Object {
	return Object{obj: c.bus.conn.Object(dest, path), ctx: c.ctx, timeout: c.timeout}
}

func (c *Client) busObject() Object {
	return Object{obj: c.bus.conn.BusObject(), ctx: c.ctx, timeout: c.timeout}
}

func (c *Client) ListNames() ([]string, error) {
	var names []string
	if err := c.busObject().Store(&names, DBUS_INTERFACE+".ListNames"); err != nil {
		return nil, err
	}
	return names, nil
}

func (c *Client) NameOwner(name string) (string, error) {
	var owner string
	if err := c.busObject().Store(&owner, DBUS_INTERFACE+".GetNameOwner", name); err != nil {
		return "", err
	}
	return owner, nil
}

// Export serves v's methods as iface at path, introspectable so peers such as
// BlueZ can discover them; a nil v removes the export.
func (c *Client) Export(v any, path dbus.ObjectPath, iface string) error {
	if err := c.bus.conn.Export(v, path, iface); err != nil {
		return err
	}
	var intro any
	if v != nil {
		intro = introspect.NewIntrospectable(&introspect.Node{
			Interfaces: []introspect.Interface{
				introspect.IntrospectData,
				{Name: iface, Methods: introspect.Methods(v)},
			},
		})
	}
	return c.bus.conn.Export(intro, path, DBUS_INTROSPECTABLE)
}
