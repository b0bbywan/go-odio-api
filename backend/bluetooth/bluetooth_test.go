package bluetooth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/events"
)

// newTestBackend builds a backend with the in-memory state a handler touches
// (status cache + events channel), without a D-Bus connection.
func newTestBackend() *BluetoothBackend {
	return &BluetoothBackend{
		events: make(chan events.Event, 16),
	}
}

func (b *BluetoothBackend) seedStatus(s BluetoothStatus) {
	b.statusCache.Store(s)
}

// A power-on that fails at start — the adapter not ready as the machine comes
// up — keeps retrying until it succeeds, without blocking the caller.
func TestStartPowerOn_RetriesUntilReady(t *testing.T) {
	b := newTestBackend()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.ctx = ctx

	var calls atomic.Int32
	done := make(chan struct{})
	b.startPowerOn(func() error {
		if calls.Add(1) < 3 {
			return errors.New("adapter not ready")
		}
		close(done)
		return nil
	}, 10*time.Millisecond)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("power up never succeeded: %d attempts", calls.Load())
	}
}

// The retry loop gives up when the backend closes: it outlives nothing.
func TestStartPowerOn_StopsWhenClosed(t *testing.T) {
	b := newTestBackend()
	ctx, cancel := context.WithCancel(context.Background())
	b.ctx = ctx

	var calls atomic.Int32
	b.startPowerOn(func() error {
		calls.Add(1)
		return errors.New("no adapter")
	}, 10*time.Millisecond)

	cancel()
	before := calls.Load()
	time.Sleep(60 * time.Millisecond)
	if after := calls.Load(); after-before > 2 {
		t.Errorf("still retrying after close: %d -> %d", before, after)
	}
}

func TestExtractString(t *testing.T) {
	tests := []struct {
		name     string
		props    map[string]dbusx.Variant
		key      string
		expected string
	}{
		{
			name: "valid string",
			props: map[string]dbusx.Variant{
				"Name": dbusx.MakeVariant("My Device"),
			},
			key:      "Name",
			expected: "My Device",
		},
		{
			name: "missing key",
			props: map[string]dbusx.Variant{
				"Other": dbusx.MakeVariant("value"),
			},
			key:      "Name",
			expected: "",
		},
		{
			name:     "empty map",
			props:    map[string]dbusx.Variant{},
			key:      "Name",
			expected: "",
		},
		{
			name: "wrong type",
			props: map[string]dbusx.Variant{
				"Name": dbusx.MakeVariant(123),
			},
			key:      "Name",
			expected: "",
		},
		{
			name: "empty string",
			props: map[string]dbusx.Variant{
				"Name": dbusx.MakeVariant(""),
			},
			key:      "Name",
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractString(tt.props, tt.key)
			if result != tt.expected {
				t.Errorf("extractString(%v, %q) = %q, want %q", tt.props, tt.key, result, tt.expected)
			}
		})
	}
}

func TestExtractBoolProp(t *testing.T) {
	tests := []struct {
		name     string
		props    map[string]dbusx.Variant
		key      BluetoothState
		expected bool
	}{
		{
			name: "true value",
			props: map[string]dbusx.Variant{
				"Connected": dbusx.MakeVariant(true),
			},
			key:      BT_STATE_CONNECTED,
			expected: true,
		},
		{
			name: "false value",
			props: map[string]dbusx.Variant{
				"Connected": dbusx.MakeVariant(false),
			},
			key:      BT_STATE_CONNECTED,
			expected: false,
		},
		{
			name: "missing key",
			props: map[string]dbusx.Variant{
				"Other": dbusx.MakeVariant(true),
			},
			key:      BT_STATE_CONNECTED,
			expected: false,
		},
		{
			name:     "empty map",
			props:    map[string]dbusx.Variant{},
			key:      BT_STATE_CONNECTED,
			expected: false,
		},
		{
			name: "wrong type string",
			props: map[string]dbusx.Variant{
				"Connected": dbusx.MakeVariant("true"),
			},
			key:      BT_STATE_CONNECTED,
			expected: false,
		},
		{
			name: "wrong type int",
			props: map[string]dbusx.Variant{
				"Connected": dbusx.MakeVariant(1),
			},
			key:      BT_STATE_CONNECTED,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractBoolProp(tt.props, tt.key)
			if result != tt.expected {
				t.Errorf("extractBoolProp(%v, %q) = %v, want %v", tt.props, tt.key, result, tt.expected)
			}
		})
	}
}

func TestBluetoothStateToString(t *testing.T) {
	tests := []struct {
		name     string
		state    BluetoothState
		expected string
	}{
		{
			name:     "powered",
			state:    BT_STATE_POWERED,
			expected: "Powered",
		},
		{
			name:     "discoverable",
			state:    BT_STATE_DISCOVERABLE,
			expected: "Discoverable",
		},
		{
			name:     "pairable",
			state:    BT_STATE_PAIRABLE,
			expected: "Pairable",
		},
		{
			name:     "trusted",
			state:    BT_STATE_TRUSTED,
			expected: "Trusted",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.state.String()
			if result != tt.expected {
				t.Errorf("toString() = %q, want %q", result, tt.expected)
			}
		})
	}
}

// onSignal tests — malformed signals must be ignored without touching D-Bus
func TestOnPropertiesChangedPaired(t *testing.T) {
	b := &BluetoothBackend{}

	tests := []struct {
		name   string
		signal *dbusx.Signal
	}{
		{
			name:   "empty body",
			signal: &dbusx.Signal{Path: "/dev/1", Body: []interface{}{}},
		},
		{
			name:   "body too short",
			signal: &dbusx.Signal{Path: "/dev/1", Body: []interface{}{"org.bluez.Device1"}},
		},
		{
			name: "body[1] wrong type",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{"org.bluez.Device1", "not a map"},
			},
		},
		{
			name: "no Paired key",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{
					"org.bluez.Device1",
					map[string]dbusx.Variant{
						"Name": dbusx.MakeVariant("Speaker"),
					},
				},
			},
		},
		{
			name: "Paired wrong type",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{
					"org.bluez.Device1",
					map[string]dbusx.Variant{
						"Paired": dbusx.MakeVariant("yes"),
					},
				},
			},
		},
		{
			name: "Paired false",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{
					"org.bluez.Device1",
					map[string]dbusx.Variant{
						"Paired": dbusx.MakeVariant(false),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b.onSignal(tt.signal)
		})
	}
}

// onSignal Connected signal parsing tests
func TestOnPropertiesChangedConnected(t *testing.T) {
	b := &BluetoothBackend{}

	tests := []struct {
		name   string
		signal *dbusx.Signal
	}{
		{
			name:   "empty body",
			signal: &dbusx.Signal{Path: "/dev/1", Body: []interface{}{}},
		},
		{
			name:   "body too short",
			signal: &dbusx.Signal{Path: "/dev/1", Body: []interface{}{"org.bluez.Device1"}},
		},
		{
			name: "body[1] wrong type",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{"org.bluez.Device1", 42},
			},
		},
		{
			name: "no Connected key",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{
					"org.bluez.Device1",
					map[string]dbusx.Variant{
						"Name": dbusx.MakeVariant("Speaker"),
					},
				},
			},
		},
		{
			name: "Connected wrong type",
			signal: &dbusx.Signal{
				Path: "/dev/1",
				Body: []interface{}{
					"org.bluez.Device1",
					map[string]dbusx.Variant{
						"Connected": dbusx.MakeVariant("yes"),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b.onSignal(tt.signal)
		})
	}
}

func TestCancelIdleTimer(t *testing.T) {
	t.Run("connected signal cancels idle timer", func(t *testing.T) {
		b := &BluetoothBackend{}
		b.idleTimer.Start(time.Hour, func() {
			t.Error("timer should have been cancelled by connected signal")
		})

		sig := &dbusx.Signal{
			Path: "/dev/1",
			Body: []interface{}{
				"org.bluez.Device1",
				map[string]dbusx.Variant{
					"Connected": dbusx.MakeVariant(true),
				},
			},
		}

		b.onSignal(sig)

		if b.idleTimer.timer != nil {
			t.Error("idleTimer should be nil after connected=true signal")
		}
	})
}

func TestManagedTimer(t *testing.T) {
	t.Run("Start arms when duration is non-zero", func(t *testing.T) {
		var mt managedTimer
		if !mt.Start(time.Hour, func() {}) {
			t.Error("Start should report it armed the timer")
		}
		if mt.timer == nil {
			t.Error("timer should be set")
		}
		mt.Cancel()
	})

	t.Run("Start is a no-op for zero duration", func(t *testing.T) {
		var mt managedTimer
		if mt.Start(0, func() { t.Error("zero-duration timer should not run") }) {
			t.Error("Start should report nothing armed")
		}
		if mt.timer != nil {
			t.Error("timer should stay nil for zero duration")
		}
	})

	t.Run("Start does not reset an armed timer", func(t *testing.T) {
		var mt managedTimer
		mt.Start(time.Hour, func() {})
		first := mt.timer
		if mt.Start(time.Hour, func() {}) {
			t.Error("Start should report no-op when already armed")
		}
		if mt.timer != first {
			t.Error("already-armed timer should be left untouched")
		}
		mt.Cancel()
	})

	t.Run("Cancel stops and clears", func(t *testing.T) {
		var mt managedTimer
		mt.timer = time.AfterFunc(time.Hour, func() {
			t.Error("timer should have been cancelled")
		})
		if !mt.Cancel() {
			t.Error("Cancel should report it cancelled a timer")
		}
		if mt.timer != nil {
			t.Error("timer should be nil after Cancel")
		}
	})

	t.Run("Cancel is a no-op when not armed", func(t *testing.T) {
		var mt managedTimer
		if mt.Cancel() {
			t.Error("Cancel should report nothing to cancel")
		}
	})
}

// adapterSignal builds a PropertiesChanged signal on the adapter interface.
func adapterSignal(changed map[string]dbusx.Variant) *dbusx.Signal {
	return &dbusx.Signal{
		Name: dbusx.DBUS_PROP_CHANGED_SIGNAL,
		Path: BLUETOOTH_PATH,
		Body: []interface{}{BLUETOOTH_ADAPTER, changed},
	}
}

// TestOnSignalAdapterPoweredOff: an external power-off (adapter Powered=false)
// resets the published status, not just the Powered flag.
func TestOnSignalAdapterPoweredOff(t *testing.T) {
	b := newTestBackend()
	b.seedStatus(BluetoothStatus{
		Powered:      true,
		Scanning:     true,
		KnownDevices: []BluetoothDevice{{Address: "AA:BB:CC:DD:EE:FF"}},
	})

	b.onSignal(adapterSignal(map[string]dbusx.Variant{
		"Powered": dbusx.MakeVariant(false),
	}))

	got := b.GetStatus()
	if got.Powered {
		t.Error("Powered should be false after power-off")
	}
	if got.Scanning {
		t.Error("Scanning should be cleared after power-off")
	}
	if got.KnownDevices != nil {
		t.Errorf("KnownDevices should be cleared after power-off, got %v", got.KnownDevices)
	}
}

// TestCheckAndStartIdleTimerNotPowered: the idle timer never arms while powered
// off (the guard also keeps it from reaching the D-Bus connected-devices check).
func TestCheckAndStartIdleTimerNotPowered(t *testing.T) {
	b := newTestBackend()
	b.idleTimeout = time.Hour
	b.seedStatus(BluetoothStatus{Powered: false})

	b.checkAndStartIdleTimer()

	if b.idleTimer.timer != nil {
		t.Error("idle timer must not arm when powered off")
	}
}

// interfacesAddedSignal builds an InterfacesAdded signal for a device.
func interfacesAddedSignal(path string, dev map[string]dbusx.Variant) *dbusx.Signal {
	return &dbusx.Signal{
		Name: DBUS_OBJ_MANAGER + ".InterfacesAdded",
		Path: "/",
		Body: []interface{}{
			dbusx.ObjectPath(path),
			map[string]map[string]dbusx.Variant{BLUETOOTH_DEVICE: dev},
		},
	}
}

func TestOnSignalDiscovered(t *testing.T) {
	dev := map[string]dbusx.Variant{
		"Address": dbusx.MakeVariant("AA:BB:CC:DD:EE:FF"),
		"Name":    dbusx.MakeVariant("Speaker"),
	}

	t.Run("merges device and emits event while scanning", func(t *testing.T) {
		b := newTestBackend()
		b.seedStatus(BluetoothStatus{Powered: true, Scanning: true})

		b.onSignal(interfacesAddedSignal("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF", dev))

		known := b.GetStatus().KnownDevices
		if len(known) != 1 || known[0].Address != "AA:BB:CC:DD:EE:FF" {
			t.Fatalf("discovered device should be merged, got %v", known)
		}
		if !drainHasEvent(b, events.TypeBluetoothDiscovered) {
			t.Errorf("expected a %s event", events.TypeBluetoothDiscovered)
		}
	})

	t.Run("ignores discovery when not scanning", func(t *testing.T) {
		b := newTestBackend()
		b.seedStatus(BluetoothStatus{Powered: true, Scanning: false})

		b.onSignal(interfacesAddedSignal("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF", dev))

		if known := b.GetStatus().KnownDevices; known != nil {
			t.Errorf("no device should be merged when not scanning, got %v", known)
		}
		if drainHasEvent(b, events.TypeBluetoothDiscovered) {
			t.Error("no discovered event expected when not scanning")
		}
	})
}

// drainHasEvent reports whether any buffered event has the given type.
func drainHasEvent(b *BluetoothBackend, eventType string) bool {
	for {
		select {
		case ev := <-b.events:
			if ev.Type == eventType {
				return true
			}
		default:
			return false
		}
	}
}
