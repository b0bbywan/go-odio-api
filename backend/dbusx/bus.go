package dbusx

import (
	"time"

	"github.com/godbus/dbus/v5"
)

// Bus is one connection to a message bus, shared by every backend that talks
// to that bus.
type Bus struct {
	conn   *dbus.Conn
	router *router
}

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

// Client is a backend's view of a shared Bus, carrying that backend's call
// timeout.
type Client struct {
	bus     *Bus
	timeout time.Duration
}

func (b *Bus) Client(timeout time.Duration) *Client {
	return &Client{bus: b, timeout: timeout}
}

func (c *Client) Object(dest string, path dbus.ObjectPath) Object {
	return Object{obj: c.bus.conn.Object(dest, path), timeout: c.timeout}
}

func (c *Client) busObject() Object {
	return Object{obj: c.bus.conn.BusObject(), timeout: c.timeout}
}

func (c *Client) ListNames() ([]string, error) {
	var names []string
	if err := c.busObject().Call(busInterface + ".ListNames").Store(&names); err != nil {
		return nil, err
	}
	return names, nil
}

func (c *Client) NameOwner(name string) (string, error) {
	var owner string
	if err := c.busObject().Call(busInterface+".GetNameOwner", name).Store(&owner); err != nil {
		return "", err
	}
	return owner, nil
}

// Export serves v's methods as iface at path; a nil v removes the export.
func (c *Client) Export(v any, path dbus.ObjectPath, iface string) error {
	return c.bus.conn.Export(v, path, iface)
}
