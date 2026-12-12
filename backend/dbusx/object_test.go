package dbusx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	testPath  = dbus.ObjectPath("/odio/test")
	testIface = "odio.Test"
)

// fakePeer answers Properties calls on testIface and hangs on any other
// interface, like a player that ignores interfaces it doesn't implement.
type fakePeer struct {
	hang chan struct{}

	mu    sync.Mutex
	props map[string]dbus.Variant
}

func (p *fakePeer) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	if iface != testIface {
		<-p.hang
		return dbus.Variant{}, dbus.MakeFailedError(errors.New("unknown interface"))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.props[prop], nil
}

func (p *fakePeer) Set(iface, prop string, v dbus.Variant) *dbus.Error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.props[prop] = v
	return nil
}

func (p *fakePeer) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.props, nil
}

// exportPeer registers a fakePeer on the session bus from its own connection
// and returns its well-known and unique names. Skips without a session bus.
func exportPeer(t *testing.T) (string, string) {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	peer := &fakePeer{
		hang:  make(chan struct{}),
		props: map[string]dbus.Variant{"Name": dbus.MakeVariant("peer")},
	}
	t.Cleanup(func() { close(peer.hang) })
	if err := conn.Export(peer, testPath, PropertiesInterface); err != nil {
		t.Fatalf("Export: %v", err)
	}

	name := fmt.Sprintf("odio.test.p%d_%d", os.Getpid(), time.Now().UnixNano())
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s) = %v, %v", name, reply, err)
	}
	return name, conn.Names()[0]
}

func sessionClient(t *testing.T, timeout time.Duration) *Client {
	t.Helper()
	bus, err := ConnectSession()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = bus.Close() })
	return bus.Client(timeout)
}

func TestObjectProperties(t *testing.T) {
	name, _ := exportPeer(t)
	obj := sessionClient(t, time.Second).Object(name, testPath)

	v, err := obj.Get(testIface, "Name")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got, _ := v.Value().(string); got != "peer" {
		t.Errorf("Get = %q, want peer", got)
	}

	if err := obj.Set(testIface, "Volume", 0.5); err != nil {
		t.Fatalf("Set: %v", err)
	}
	props, err := obj.GetAll(testIface)
	if err != nil {
		t.Fatalf("GetAll: %v", err)
	}
	if got, _ := props["Volume"].Value().(float64); got != 0.5 {
		t.Errorf("Volume = %v, want 0.5", props["Volume"])
	}
	if len(props) != 2 {
		t.Errorf("GetAll returned %d properties, want 2", len(props))
	}
}

func TestCallTimeout(t *testing.T) {
	name, _ := exportPeer(t)
	obj := sessionClient(t, 50*time.Millisecond).Object(name, testPath)

	start := time.Now()
	_, err := obj.Get("odio.Unknown", "Name")
	var timeoutErr *TimeoutError
	if !errors.As(err, &timeoutErr) {
		t.Fatalf("Get error = %v, want TimeoutError", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("call took %s, deadline not enforced", elapsed)
	}
}

func TestCallTimeoutOverride(t *testing.T) {
	name, _ := exportPeer(t)
	obj := sessionClient(t, time.Minute).Object(name, testPath)

	start := time.Now()
	err := obj.CallTimeout(50*time.Millisecond, PropertiesInterface+".Get", "odio.Unknown", "Name")
	var timeoutErr *TimeoutError
	if !errors.As(err, &timeoutErr) {
		t.Fatalf("CallTimeout error = %v, want TimeoutError", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("call took %s, override not applied", elapsed)
	}
}

func TestClientCloseAbortsCalls(t *testing.T) {
	name, _ := exportPeer(t)
	c := sessionClient(t, time.Minute)
	obj := c.Object(name, testPath)

	failed := make(chan error, 1)
	go func() {
		_, err := obj.Get("odio.Unknown", "Name")
		failed <- err
	}()
	time.Sleep(50 * time.Millisecond)
	c.Close()

	select {
	case err := <-failed:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("in-flight call error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight call outlived Close")
	}

	if _, err := obj.Get(testIface, "Name"); !errors.Is(err, context.Canceled) {
		t.Errorf("call after Close error = %v, want context.Canceled", err)
	}
	if _, err := c.bus.Client(time.Second).Object(name, testPath).Get(testIface, "Name"); err != nil {
		t.Errorf("another client of the bus broken by Close: %v", err)
	}
}

func TestNames(t *testing.T) {
	name, unique := exportPeer(t)
	c := sessionClient(t, time.Second)

	names, err := c.ListNames()
	if err != nil {
		t.Fatalf("ListNames: %v", err)
	}
	if !slices.Contains(names, name) {
		t.Errorf("ListNames misses %s", name)
	}

	owner, err := c.NameOwner(name)
	if err != nil {
		t.Fatalf("NameOwner: %v", err)
	}
	if owner != unique {
		t.Errorf("NameOwner = %s, want %s", owner, unique)
	}
}

func TestExport(t *testing.T) {
	c := sessionClient(t, time.Second)
	peer := &fakePeer{props: map[string]dbus.Variant{"Name": dbus.MakeVariant("self")}}
	if err := c.Export(peer, testPath, PropertiesInterface); err != nil {
		t.Fatalf("Export: %v", err)
	}

	self := c.bus.conn.Names()[0]
	v, err := sessionClient(t, time.Second).Object(self, testPath).Get(testIface, "Name")
	if err != nil {
		t.Fatalf("Get on exported object: %v", err)
	}
	if got, _ := v.Value().(string); got != "self" {
		t.Errorf("Get = %q, want self", got)
	}
}

func TestExportIntrospectable(t *testing.T) {
	c := sessionClient(t, time.Second)
	peer := &fakePeer{props: map[string]dbus.Variant{}}
	if err := c.Export(peer, testPath, PropertiesInterface); err != nil {
		t.Fatalf("Export: %v", err)
	}

	obj := sessionClient(t, time.Second).Object(c.bus.conn.Names()[0], testPath)
	introspect := func() string {
		t.Helper()
		var xml string
		if err := obj.Store(&xml, introspectableInterface+".Introspect"); err != nil {
			t.Fatalf("Introspect: %v", err)
		}
		return xml
	}

	xml := introspect()
	for _, want := range []string{`<interface name="` + PropertiesInterface + `">`, `<method name="GetAll">`} {
		if !strings.Contains(xml, want) {
			t.Errorf("introspection misses %s:\n%s", want, xml)
		}
	}

	if err := c.Export(nil, testPath, PropertiesInterface); err != nil {
		t.Fatalf("Export(nil): %v", err)
	}
	if xml := introspect(); strings.Contains(xml, PropertiesInterface) {
		t.Errorf("introspection still lists %s after removal:\n%s", PropertiesInterface, xml)
	}
}
