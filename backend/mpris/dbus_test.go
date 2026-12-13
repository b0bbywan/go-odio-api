package mpris

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/config"
)

// silentTracklistPlayer mimics Kodi: it answers the two mandatory interfaces
// but never replies to a GetAll on TrackList.
type silentTracklistPlayer struct {
	hang chan struct{}
}

func (p *silentTracklistPlayer) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	switch iface {
	case MPRIS_INTERFACE:
		return map[string]dbus.Variant{"Identity": dbus.MakeVariant("Silent")}, nil
	case MPRIS_PLAYER_IFACE:
		return map[string]dbus.Variant{
			"PlaybackStatus": dbus.MakeVariant("Playing"),
			"CanPlay":        dbus.MakeVariant(true),
		}, nil
	}
	<-p.hang
	return nil, dbus.MakeFailedError(errors.New("unknown interface"))
}

func (p *silentTracklistPlayer) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	<-p.hang
	return dbus.Variant{}, dbus.MakeFailedError(errors.New("unknown interface"))
}

// exportSilentPlayer registers the fake player on the session bus under a
// unique MPRIS name. Skips the test when no session bus is reachable.
func exportSilentPlayer(t *testing.T) string {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	if err := conn.Export(&silentTracklistPlayer{hang: hang}, MPRIS_PATH, dbusx.DBUS_PROP_IFACE); err != nil {
		t.Fatalf("Export: %v", err)
	}

	name := fmt.Sprintf("%s.odio_test_%d_%d", MPRIS_PREFIX, os.Getpid(), time.Now().UnixNano())
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s) = %v, %v", name, reply, err)
	}
	return name
}

func startBackend(t *testing.T, timeout time.Duration) *MPRISBackend {
	t.Helper()
	buses := &dbusx.Buses{}
	t.Cleanup(func() { _ = buses.Close() })
	b, err := New(context.Background(), &config.MPRISConfig{Enabled: true, Timeout: timeout}, buses)
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- b.Start() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start blocked on the silent TrackList probe")
	}
	return b
}

func findPlayer(t *testing.T, b *MPRISBackend, name string) *Player {
	t.Helper()
	players, err := b.ListPlayers()
	if err != nil {
		t.Fatalf("ListPlayers: %v", err)
	}
	for i := range players {
		if players[i].BusName == name {
			return &players[i]
		}
	}
	return nil
}

// A player that never answers the optional TrackList probe must still be
// listed, without tracklist support, once the call deadline expires.
func TestSilentTracklistPlayerIsListed(t *testing.T) {
	name := exportSilentPlayer(t)
	b := startBackend(t, 100*time.Millisecond)
	defer b.Close()

	p := findPlayer(t, b, name)
	if p == nil {
		t.Fatalf("player %s not listed", name)
	}
	if p.TracklistSupported {
		t.Error("TracklistSupported = true, want false")
	}
	if p.Identity != "Silent" {
		t.Errorf("Identity = %q, want Silent", p.Identity)
	}
}

func TestCallTimeoutError(t *testing.T) {
	name := exportSilentPlayer(t)
	b := startBackend(t, 50*time.Millisecond)
	defer b.Close()

	start := time.Now()
	_, err := b.object(name).Get(MPRIS_TRACKLIST_IFACE, "Tracks")
	var timeoutErr *dbusx.TimeoutError
	if !errors.As(err, &timeoutErr) {
		t.Fatalf("Get error = %v, want dbusx.TimeoutError", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("call took %s, deadline not enforced", elapsed)
	}
}

// Close must wait for the listener's in-flight handler: a player appearing
// right before shutdown used to reach notify() after the events channel was
// closed and panic the process.
func TestCloseDuringInFlightReload(t *testing.T) {
	b := startBackend(t, 500*time.Millisecond)

	// Appears after Start so it is handled by the listener, not ListPlayers.
	exportSilentPlayer(t)
	time.Sleep(50 * time.Millisecond)

	closed := make(chan struct{})
	go func() {
		b.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return")
	}
	for {
		select {
		case _, ok := <-b.Events():
			if !ok {
				return
			}
		case <-time.After(time.Second):
			t.Fatal("events channel still open after Close")
		}
	}
}

// latePlayer mimics shairport-sync: it takes its name before its object is
// ready, failing every GetAll until then.
type latePlayer struct {
	ready atomic.Bool
	tried chan struct{} // closed on the first GetAll refused
	once  sync.Once
}

func (p *latePlayer) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	if !p.ready.Load() {
		p.once.Do(func() { close(p.tried) })
		return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownObject", nil)
	}
	switch iface {
	case MPRIS_INTERFACE:
		return map[string]dbus.Variant{"Identity": dbus.MakeVariant("Late")}, nil
	case MPRIS_PLAYER_IFACE:
		return map[string]dbus.Variant{"PlaybackStatus": dbus.MakeVariant("Playing")}, nil
	}
	return nil, dbus.MakeFailedError(errors.New("unknown interface"))
}

func (p *latePlayer) Get(iface, prop string) (dbus.Variant, *dbus.Error) {
	return dbus.Variant{}, dbus.MakeFailedError(errors.New("unknown property"))
}

// exportLatePlayer registers a latePlayer under a unique MPRIS name and
// returns the connection it signals from.
func exportLatePlayer(t *testing.T) (*dbus.Conn, *latePlayer, string) {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	p := &latePlayer{tried: make(chan struct{})}
	if err := conn.Export(p, MPRIS_PATH, dbusx.DBUS_PROP_IFACE); err != nil {
		t.Fatalf("Export: %v", err)
	}

	name := fmt.Sprintf("%s.odio_late_%d_%d", MPRIS_PREFIX, os.Getpid(), time.Now().UnixNano())
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName(%s) = %v, %v", name, reply, err)
	}
	return conn, p, name
}

// readyAndSignal waits for the backend's refused load, then makes the player
// ready and emits its first PropertiesChanged.
func readyAndSignal(t *testing.T, conn *dbus.Conn, p *latePlayer) {
	t.Helper()
	select {
	case <-p.tried:
	case <-time.After(2 * time.Second):
		t.Fatal("backend never tried to load the player")
	}
	p.ready.Store(true)
	changed := map[string]dbus.Variant{"PlaybackStatus": dbus.MakeVariant("Playing")}
	if err := conn.Emit(MPRIS_PATH, dbusx.DBUS_PROP_CHANGED_SIGNAL, MPRIS_PLAYER_IFACE, changed, []string{}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
}

func waitForPlayer(t *testing.T, b *MPRISBackend, name string) *Player {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := findPlayer(t, b, name); p != nil {
			return p
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("player %s never listed", name)
	return nil
}

// A player appearing before its object is exported is loaded on its first signal.
func TestPlayerAppearingTooEarlyIsLoadedOnItsFirstSignal(t *testing.T) {
	b := startBackend(t, 500*time.Millisecond)
	defer b.Close()

	conn, p, name := exportLatePlayer(t)
	readyAndSignal(t, conn, p)

	if got := waitForPlayer(t, b, name); got.Identity != "Late" {
		t.Errorf("Identity = %q, want Late", got.Identity)
	}
}

// Same for a player that is not ready yet when the backend starts.
func TestPlayerNotReadyAtStartIsLoadedOnItsFirstSignal(t *testing.T) {
	conn, p, name := exportLatePlayer(t)
	b := startBackend(t, 500*time.Millisecond)
	defer b.Close()

	readyAndSignal(t, conn, p)

	if got := waitForPlayer(t, b, name); got.Identity != "Late" {
		t.Errorf("Identity = %q, want Late", got.Identity)
	}
}
