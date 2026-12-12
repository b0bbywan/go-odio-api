package dbusx

import (
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func signal(path dbus.ObjectPath, body ...any) *dbus.Signal {
	return &dbus.Signal{Path: path, Name: testIface + ".Changed", Body: body}
}

type recorder struct {
	mu   sync.Mutex
	got  []*dbus.Signal
	seen chan struct{}
}

func newRecorder() *recorder {
	return &recorder{seen: make(chan struct{}, 1024)}
}

func (r *recorder) handle(sig *dbus.Signal) {
	r.mu.Lock()
	r.got = append(r.got, sig)
	r.mu.Unlock()
	r.seen <- struct{}{}
}

func (r *recorder) wait(t *testing.T, n int) []*dbus.Signal {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-r.seen:
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d signals, want %d", i, n)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*dbus.Signal(nil), r.got...)
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

func TestRouterRoutesByMatch(t *testing.T) {
	r := &router{}
	bluez, systemd := newRecorder(), newRecorder()
	defer r.subscribe(bluez.handle, []Match{{PathNamespace: "/org/bluez"}}).Close()
	defer r.subscribe(systemd.handle, []Match{
		{PathNamespace: "/org/freedesktop/systemd1"},
		{Path: "/org/freedesktop/DBus"},
	}).Close()

	r.DeliverSignal(testIface, "Changed", signal("/org/bluez/hci0"))
	r.DeliverSignal(testIface, "Changed", signal("/org/freedesktop/systemd1/unit/a"))
	r.DeliverSignal(testIface, "Changed", signal("/org/freedesktop/DBus"))
	r.DeliverSignal(testIface, "Changed", signal("/org/nobody"))

	if got := bluez.wait(t, 1); got[0].Path != "/org/bluez/hci0" {
		t.Errorf("bluez got %s", got[0].Path)
	}
	systemd.wait(t, 2)

	time.Sleep(20 * time.Millisecond)
	if n := bluez.count(); n != 1 {
		t.Errorf("bluez got %d signals, want 1", n)
	}
	if n := systemd.count(); n != 2 {
		t.Errorf("systemd got %d signals, want 2", n)
	}
}

// A signal selected by several matches of one subscription is handled once.
func TestRouterDeliversOncePerSubscription(t *testing.T) {
	r := &router{}
	rec := newRecorder()
	defer r.subscribe(rec.handle, []Match{{PathNamespace: "/org"}, {Interface: testIface}}).Close()

	r.DeliverSignal(testIface, "Changed", signal("/org/bluez"))
	rec.wait(t, 1)

	time.Sleep(20 * time.Millisecond)
	if n := rec.count(); n != 1 {
		t.Errorf("got %d signals, want 1", n)
	}
}

func TestRouterKeepsOrder(t *testing.T) {
	const n = 500
	r := &router{}
	rec := newRecorder()
	defer r.subscribe(rec.handle, []Match{{}}).Close()

	for i := 0; i < n; i++ {
		r.DeliverSignal(testIface, "Changed", signal("/a", i))
	}

	for i, sig := range rec.wait(t, n) {
		if got := sig.Body[0].(int); got != i {
			t.Fatalf("signal %d carries %d", i, got)
		}
	}
}

// The read loop must stay free while a handler is stuck, and a stuck
// subscriber must not hold back the others.
func TestRouterNeverBlocksDelivery(t *testing.T) {
	r := &router{}
	release := make(chan struct{})
	stuck := r.subscribe(func(*dbus.Signal) { <-release }, []Match{{}})
	other := newRecorder()
	defer r.subscribe(other.handle, []Match{{}}).Close()

	delivered := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			r.DeliverSignal(testIface, "Changed", signal("/a", i))
		}
		close(delivered)
	}()
	select {
	case <-delivered:
	case <-time.After(2 * time.Second):
		t.Fatal("DeliverSignal blocked on a stuck handler")
	}
	other.wait(t, 100)

	close(release)
	stuck.Close()
}

func TestSubscriptionCloseWaitsForHandler(t *testing.T) {
	r := &router{}
	entered, release := make(chan struct{}), make(chan struct{})
	var calls int
	s := r.subscribe(func(*dbus.Signal) {
		calls++
		close(entered)
		<-release
	}, []Match{{}})

	r.DeliverSignal(testIface, "Changed", signal("/a"))
	r.DeliverSignal(testIface, "Changed", signal("/a"))
	<-entered

	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while the handler was running")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not return")
	}

	r.DeliverSignal(testIface, "Changed", signal("/a"))
	time.Sleep(20 * time.Millisecond)
	if calls != 1 {
		t.Errorf("handler ran %d times, want 1: nothing may run after Close", calls)
	}
	s.Close()
}

func emitter(t *testing.T) *dbus.Conn {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestSubscribeOnBus(t *testing.T) {
	conn := emitter(t)
	c := sessionClient(t, time.Second)

	mine, other := newRecorder(), newRecorder()
	sub, err := c.Subscribe(mine.handle, Match{Interface: testIface, Path: testPath, Arg0: "mine"})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	otherSub, err := c.Subscribe(other.handle, Match{Interface: testIface, Path: testPath, Arg0: "other"})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer otherSub.Close()

	emit := func(arg0 string) {
		t.Helper()
		if err := conn.Emit(testPath, testIface+".Changed", arg0); err != nil {
			t.Fatalf("Emit: %v", err)
		}
	}
	emit("mine")
	emit("other")

	if got := mine.wait(t, 1); got[0].Body[0] != "mine" {
		t.Errorf("mine got %v", got[0].Body)
	}
	if got := other.wait(t, 1); got[0].Body[0] != "other" {
		t.Errorf("other got %v", got[0].Body)
	}

	sub.Close()
	emit("mine")
	emit("other")
	other.wait(t, 1)
	if n := mine.count(); n != 1 {
		t.Errorf("closed subscription got %d signals, want 1", n)
	}
}

// A handler calling back on the bus needs the read loop to deliver its reply.
func TestHandlerCanCallBus(t *testing.T) {
	name, unique := exportPeer(t)
	conn := emitter(t)
	c := sessionClient(t, time.Second)

	owner := make(chan string, 1)
	sub, err := c.Subscribe(func(*dbus.Signal) {
		o, _ := c.NameOwner(name)
		owner <- o
	}, Match{Interface: testIface, Path: testPath})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer sub.Close()

	if err := conn.Emit(testPath, testIface+".Changed"); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	select {
	case got := <-owner:
		if got != unique {
			t.Errorf("NameOwner in handler = %q, want %q", got, unique)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler call did not return")
	}
}
