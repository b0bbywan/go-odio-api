package bluetooth

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/logger"
)

var macRegex = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}$`)

func (b *BluetoothBackend) getAdapterProp(prop BluetoothState) (dbus.Variant, error) {
	return b.adapter().Get(BLUETOOTH_ADAPTER, prop.String())
}

func (b *BluetoothBackend) adapter() dbusx.Object {
	return b.getObj(BLUETOOTH_PREFIX, BLUETOOTH_PATH)
}

func (b *BluetoothBackend) setAdapterProp(prop string, value interface{}) error {
	return b.adapter().Set(BLUETOOTH_ADAPTER, prop, value)
}

// upsertDevice returns a copy of devices with d replacing any entry sharing its
// address, or appended if new. It copies rather than mutating in place because
// the slice is shared with the cached status read by other goroutines.
func upsertDevice(devices []BluetoothDevice, d BluetoothDevice) []BluetoothDevice {
	out := make([]BluetoothDevice, len(devices), len(devices)+1)
	copy(out, devices)
	for i := range out {
		if out[i].Address == d.Address {
			out[i] = d
			return out
		}
	}
	return append(out, d)
}

func (b *BluetoothBackend) exportAgent(agent *bluezAgent) error {
	path := agent.Path()
	iface := agent.Interface()

	// Export the agent object to D-Bus
	if err := b.bus.Export(agent, path, iface); err != nil {
		return err
	}

	// Export introspection data so BlueZ can discover the agent's methods
	node := &introspect.Node{
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			{
				Name:    iface,
				Methods: introspect.Methods(agent),
			},
		},
	}
	return b.bus.Export(
		introspect.NewIntrospectable(node),
		path,
		DBUS_INTROSPECTABLE,
	)
}

func (b *BluetoothBackend) getObj(prefix, path string) dbusx.Object {
	return b.bus.Object(prefix, dbus.ObjectPath(path))
}

// iterateAdapterDevices iterates over all devices belonging to our adapter
// and calls the provided function for each device
func (b *BluetoothBackend) iterateAdapterDevices(fn func(path dbus.ObjectPath, props map[string]dbus.Variant) bool) error {
	managedObjects, err := b.getManagedObjects()
	if err != nil {
		return err
	}

	for path, ifaces := range managedObjects {
		dev, ok := ifaces[BLUETOOTH_DEVICE]
		if !ok {
			continue
		}

		// Filter by adapter
		if adapterPathVar, ok := dev[BT_PROP_ADAPTER]; ok {
			adapterPath, ok := adapterPathVar.Value().(dbus.ObjectPath)
			if !ok {
				logger.Warn("[bluetooth] invalid adapter path type for device %v", path)
				continue
			}
			if string(adapterPath) != BLUETOOTH_PATH {
				continue
			}
		}

		// Call the callback, stop if it returns false
		if !fn(path, dev) {
			break
		}
	}

	return nil
}

// listDevices returns the adapter's devices straight from BlueZ, which is the
// single source of truth for their state. The paired/trusted/connected flags
// let callers tell a known speaker from a freshly scanned one.
func (b *BluetoothBackend) listDevices() ([]BluetoothDevice, error) {
	devices := []BluetoothDevice{}

	err := b.iterateAdapterDevices(func(path dbus.ObjectPath, props map[string]dbus.Variant) bool {
		devices = append(devices, BluetoothDevice{
			Address:   extractString(props, BT_PROP_ADDRESS),
			Name:      extractString(props, BT_PROP_NAME),
			Paired:    extractBoolProp(props, BT_STATE_PAIRED),
			Bonded:    extractBoolProp(props, BT_STATE_BONDED),
			Trusted:   extractBoolProp(props, BT_STATE_TRUSTED),
			Connected: extractBoolProp(props, BT_STATE_CONNECTED),
		})
		return true
	})

	return devices, err
}

func extractString(props map[string]dbus.Variant, key string) string {
	s, _ := dbusx.Prop[string](props, key)
	return s
}

func extractBoolProp(props map[string]dbus.Variant, key BluetoothState) bool {
	v, _ := dbusx.Prop[bool](props, key.String())
	return v
}

// validateAddress checks that address is a well-formed Bluetooth MAC.
func validateAddress(address string) error {
	if !macRegex.MatchString(address) {
		return fmt.Errorf("%w: %q", ErrInvalidAddress, address)
	}
	return nil
}

// devicePath derives the BlueZ object path for a device on our adapter:
// AA:BB:CC:DD:EE:FF -> /org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF
func devicePath(address string) dbus.ObjectPath {
	mac := strings.ReplaceAll(strings.ToUpper(address), ":", "_")
	return dbus.ObjectPath(BLUETOOTH_PATH + "/dev_" + mac)
}

// addressFromPath is the inverse of devicePath; returns "" if path is not a device path.
func addressFromPath(path dbus.ObjectPath) string {
	s := string(path)
	idx := strings.LastIndex(s, "/dev_")
	if idx == -1 {
		return ""
	}
	return strings.ReplaceAll(s[idx+len("/dev_"):], "_", ":")
}

func (b *BluetoothBackend) startDiscovery() error {
	if err := b.adapter().Call(ADAPTER_START_DISCOVERY).Err; err != nil {
		logger.Warn("[bluetooth] failed to start discovery: %v", err)
		return err
	}
	return nil
}

func (b *BluetoothBackend) stopDiscovery() error {
	if err := b.adapter().Call(ADAPTER_STOP_DISCOVERY).Err; err != nil {
		logger.Warn("[bluetooth] failed to stop discovery: %v", err)
		return err
	}
	return nil
}

// setDiscoveryFilter restricts discovery to BR/EDR (classic) transport, which
// is what audio speakers/headphones use, and cuts down on BLE noise.
func (b *BluetoothBackend) setDiscoveryFilter() error {
	filter := map[string]dbus.Variant{
		"Transport": dbus.MakeVariant("bredr"),
	}
	if err := b.adapter().Call(ADAPTER_DISCOVERY_FILTER, filter).Err; err != nil {
		logger.Warn("[bluetooth] failed to set discovery filter: %v", err)
		return err
	}
	return nil
}

// connectDevice gets the pairing deadline: a first connect bonds the device
// and takes several seconds, well past the generic call timeout.
func (b *BluetoothBackend) connectDevice(path dbus.ObjectPath) error {
	return b.getObj(BLUETOOTH_PREFIX, string(path)).CallTimeout(b.pairingTimeout, DEVICE_CONNECT).Err
}

func (b *BluetoothBackend) disconnectDevice(path dbus.ObjectPath) error {
	return b.getObj(BLUETOOTH_PREFIX, string(path)).Call(DEVICE_DISCONNECT).Err
}

func (b *BluetoothBackend) getAdapterBoolProp(prop BluetoothState) bool {
	v, err := b.getAdapterProp(prop)
	if err != nil {
		logger.Warn("[bluetooth] failed to get adapter %s: %v", prop, err)
		return false
	}
	val, _ := dbusx.Extract[bool](v)
	return val
}

func (b *BluetoothBackend) isAdapterOn() bool {
	return b.getAdapterBoolProp(BT_STATE_POWERED)
}

func (b *BluetoothBackend) isPairable() bool {
	return b.getAdapterBoolProp(BT_STATE_PAIRABLE)
}

func (b *BluetoothBackend) isDiscoverable() bool {
	return b.getAdapterBoolProp(BT_STATE_DISCOVERABLE)
}

func (b *BluetoothBackend) hasConnectedDevices() bool {
	connected := false
	err := b.iterateAdapterDevices(func(path dbus.ObjectPath, props map[string]dbus.Variant) bool {
		if extractBoolProp(props, BT_STATE_CONNECTED) {
			connected = true
			return false // stop iterating
		}
		return true
	})
	if err != nil {
		logger.Warn("[bluetooth] failed to check connected devices: %v", err)
	}
	return connected
}

func (b *BluetoothBackend) trustDevice(path dbus.ObjectPath) bool {
	obj := b.getObj(BLUETOOTH_PREFIX, string(path))
	if err := obj.Set(BLUETOOTH_DEVICE, BT_STATE_TRUSTED.String(), true); err != nil {
		logger.Warn("[bluetooth] failed to trust device: %v", err)
		return false
	}
	return true
}

func (b *BluetoothBackend) SetPairable(state bool) error {
	if err := b.setAdapterProp(BT_STATE_PAIRABLE.String(), state); err != nil {
		logger.Warn("[bluetooth] failed to set adapter pairable %v: %v", state, err)
		return err
	}
	return nil
}

func (b *BluetoothBackend) SetDiscoverable(state bool) error {
	if err := b.setAdapterProp(BT_STATE_DISCOVERABLE.String(), state); err != nil {
		logger.Warn("[bluetooth] failed to set adapter discoverable %v: %v", state, err)
		return err
	}
	return nil
}

func (b *BluetoothBackend) SetDiscoverableAndPairable(state bool) error {
	if err := b.SetDiscoverable(state); err != nil {
		return err
	}

	if err := b.SetPairable(state); err != nil {
		return err
	}

	return nil
}

func (b *BluetoothBackend) PowerOnAdapter(state bool) error {
	if err := b.setAdapterProp(BT_STATE_POWERED.String(), state); err != nil {
		logger.Warn("[bluetooth] failed to set adapter powered %v: %v", state, err)
		return err
	}
	return nil
}

func (b *BluetoothBackend) SetTimeOut(prop string) error {
	if err := b.setAdapterProp(prop, uint32(b.pairingTimeout.Seconds())); err != nil {
		logger.Warn("[bluetooth] failed to set adapter %s timeout: %v", prop, err)
		return err
	}
	return nil
}

func (b *BluetoothBackend) getManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, error) {
	objManager := b.getObj(BLUETOOTH_PREFIX, "/")
	var managedObjects map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	if err := objManager.Call(MANAGED_OBJECTS).Store(&managedObjects); err != nil {
		logger.Warn("[bluetooth] failed to query BlueZ managed objects: %v", err)
		return nil, err
	}
	return managedObjects, nil
}

func (b *BluetoothBackend) CheckBluetoothSupport() error {
	managedObjects, err := b.getManagedObjects()
	if err != nil {
		return err
	}

	found := false
	for _, ifaces := range managedObjects {
		if _, ok := ifaces[BLUETOOTH_ADAPTER]; ok {
			found = true
			break
		}
	}
	if !found {
		logger.Info("[bluetooth] no adapter found, Bluetooth not supported")
		return &bluetoothUnsupportedError{}
	}

	return nil
}

func (b *BluetoothBackend) RequestNoInputOutputAgent(manager dbusx.Object) error {
	if err := manager.Call(
		REGISTER_AGENT,
		dbus.ObjectPath(AGENT_PATH),
		AGENT_CAPABILITY,
	).Err; err != nil {
		logger.Warn("[bluetooth] failed to register agent with capability %s: %v", AGENT_CAPABILITY, err)
		return err
	}

	if err := manager.Call(
		REQUEST_AGENT,
		dbus.ObjectPath(AGENT_PATH),
	).Err; err != nil {
		logger.Warn("[bluetooth] failed to request default agent: %v", err)
		return err
	}
	logger.Debug("[bluetooth] Agent configuration success")
	return nil
}

func (b *BluetoothBackend) unregisterAgent() {
	if b.agent == nil {
		return
	}

	manager := b.getObj(BLUETOOTH_PREFIX, BLUEZ_PATH)
	if err := manager.Call(
		UNREGISTER_AGENT,
		dbus.ObjectPath(AGENT_PATH),
	).Err; err != nil {
		logger.Warn("[bluetooth] failed to unregister agent %s: %v", AGENT_PATH, err)
	}

	b.agent = nil
}
