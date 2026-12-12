package bluetooth

import (
	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/logger"
)

// onSignal dispatches PropertiesChanged (adapter/device) and InterfacesAdded
// (scan discovery) signals to their handlers.
func (b *BluetoothBackend) onSignal(sig *dbusx.Signal) {
	if sig.Name == DBUS_OBJ_MANAGER+".InterfacesAdded" {
		if path, props, ok := parseInterfacesAdded(sig); ok {
			b.handleDiscoveredDevice(path, props)
		}
		return
	}
	iface, changed, _, ok := dbusx.PropertiesChanged(sig)
	if !ok {
		logger.Debug("[bluetooth] malformed PropertiesChanged from %s ignored", sig.Path)
		return
	}
	logger.Debug("[bluetooth] signal from %s (%s): changed properties=%v", sig.Path, iface, changedKeys(changed))
	switch iface {
	case BLUETOOTH_ADAPTER:
		b.onAdapterPropertiesChanged(changed)
	case BLUETOOTH_DEVICE:
		b.onDevicePropertiesChanged(sig.Path, changed)
	}
}

func (b *BluetoothBackend) onDevicePropertiesChanged(path dbusx.ObjectPath, changed map[string]dbusx.Variant) {
	// Ignore the RSSI/TxPower churn a scan generates.
	if !changedAny(changed, BT_STATE_CONNECTED, BT_STATE_PAIRED) {
		return
	}

	refresh := false
	defer func() {
		if refresh {
			b.refreshDevices()
		}
	}()

	if connected, ok := dbusx.Prop[bool](changed, BT_STATE_CONNECTED.String()); ok {
		logger.Info("[bluetooth] device %s Connected=%v", path, connected)
		if connected {
			b.cancelIdleTimer()
			refresh = true
			return
		}
		b.checkAndStartIdleTimer()
		refresh = true
		return
	}

	if paired, ok := dbusx.Prop[bool](changed, BT_STATE_PAIRED.String()); ok && paired {
		logger.Info("[bluetooth] device %s paired successfully", path)
		if ok = b.trustDevice(path); !ok {
			logger.Warn("[bluetooth] failed to trust device %s", path)
			return
		}

		logger.Info("[bluetooth] device %s trusted", path)
		refresh = true
		if err := b.SetDiscoverableAndPairable(false); err != nil {
			logger.Warn("[bluetooth] failed to stop pairing mode: %v", err)
		}
	}
}

func (b *BluetoothBackend) onAdapterPropertiesChanged(changed map[string]dbusx.Variant) {
	if powered, ok := dbusx.Prop[bool](changed, BT_STATE_POWERED.String()); ok {
		b.onAdapterPoweredChanged(powered)
	}

	if discoverable, ok := dbusx.Prop[bool](changed, BT_STATE_DISCOVERABLE.String()); ok {
		logger.Debug("[bluetooth] adapter Discoverable=%v", discoverable)
		b.updateStatus(func(s *BluetoothStatus) {
			s.Discoverable = discoverable
		})
	}

	if pairable, ok := dbusx.Prop[bool](changed, BT_STATE_PAIRABLE.String()); ok {
		logger.Debug("[bluetooth] adapter Pairable=%v", pairable)
		b.updateStatus(func(s *BluetoothStatus) {
			s.Pairable = pairable
			if !pairable {
				logger.Info("[bluetooth] pairing mode ended")
				s.PairingActive = false
				s.PairingUntil = nil
			}
		})
	}
}

// onAdapterPoweredChanged reacts to power transitions, ours or external (CLI/GNOME).
func (b *BluetoothBackend) onAdapterPoweredChanged(powered bool) {
	if powered {
		logger.Info("[bluetooth] adapter powered on")
		b.updateStatus(func(s *BluetoothStatus) {
			s.Powered = true
		})
		b.refreshDevices()
		b.checkAndStartIdleTimer()
		return
	}
	logger.Info("[bluetooth] adapter powered off")
	b.cancelIdleTimer()
	b.cleanupPoweredState()
}

// parseInterfacesAdded extracts the device path and Device1 properties from an
// InterfacesAdded signal. ok is false when the signal is not about a Device1.
func parseInterfacesAdded(sig *dbusx.Signal) (dbusx.ObjectPath, map[string]dbusx.Variant, bool) {
	if sig == nil {
		return "", nil, false
	}
	path, ok := dbusx.Arg[dbusx.ObjectPath](sig, 0)
	if !ok {
		return "", nil, false
	}
	ifaces, ok := dbusx.Arg[map[string]map[string]dbusx.Variant](sig, 1)
	if !ok {
		return "", nil, false
	}
	dev, ok := ifaces[BLUETOOTH_DEVICE]
	if !ok {
		return "", nil, false
	}
	return path, dev, true
}

func changedAny(changed map[string]dbusx.Variant, keys ...BluetoothState) bool {
	for _, k := range keys {
		if _, ok := changed[k.String()]; ok {
			return true
		}
	}
	return false
}

func changedKeys(changed map[string]dbusx.Variant) []string {
	keys := make([]string, 0, len(changed))
	for k := range changed {
		keys = append(keys, k)
	}
	return keys
}
