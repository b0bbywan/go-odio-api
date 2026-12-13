package bluetooth

import (
	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/events"
	"github.com/b0bbywan/go-odio-api/logger"
)

// StartScan begins active device discovery. Discovered devices appear in the
// status device list and are pushed through bluetooth.discovered events; the
// scan runs until StopScan is called or scanTimeout elapses.
func (b *BluetoothBackend) StartScan() error {
	if !b.isAdapterOn() {
		if err := b.PowerUp(); err != nil {
			return err
		}
	}

	b.scanMu.Lock()
	defer b.scanMu.Unlock()

	if b.GetStatus().Scanning {
		return nil
	}

	// Best-effort: focus on classic audio devices, but keep scanning on failure.
	if err := b.setDiscoveryFilter(); err != nil {
		logger.Warn("[bluetooth] discovery filter not applied, scanning unfiltered: %v", err)
	}

	if err := b.startDiscovery(); err != nil {
		return err
	}

	b.startScanTimer()
	// A scan is activity: don't let the idle timer power the adapter off mid-scan.
	b.cancelIdleTimer()

	b.updateStatus(func(s *BluetoothStatus) {
		s.Scanning = true
	})
	logger.Info("[bluetooth] scan started")
	return nil
}

// StopScan ends active discovery. It is idempotent. Scanning is cleared
// unconditionally: StopScan also runs on the power-down path (adapter already
// off) where StopDiscovery fails, and we must still converge to not-scanning;
// the BlueZ error is surfaced to the caller.
func (b *BluetoothBackend) StopScan() error {
	b.scanMu.Lock()
	defer b.scanMu.Unlock()

	if !b.GetStatus().Scanning {
		return nil
	}

	b.cancelScanTimer()
	err := b.stopDiscovery()
	b.updateStatus(func(s *BluetoothStatus) {
		s.Scanning = false
	})
	b.refreshDevices()
	// Re-arm the idle timer we suppressed in StartScan; it no-ops if a device
	// got connected, otherwise it resumes the auto-power-off countdown.
	b.checkAndStartIdleTimer()
	logger.Info("[bluetooth] scan stopped")
	return err
}

// startScanTimer schedules an automatic StopScan after scanTimeout (0 disables it).
func (b *BluetoothBackend) startScanTimer() {
	armed := b.scanTimer.Start(b.scanTimeout, func() {
		logger.Info("[bluetooth] scan timeout reached after %v, stopping scan", b.scanTimeout)
		if err := b.StopScan(); err != nil {
			logger.Warn("[bluetooth] failed to stop scan on timeout: %v", err)
		}
	})
	if armed {
		logger.Info("[bluetooth] scan timer started (%v)", b.scanTimeout)
	}
}

// cancelScanTimer stops the auto-stop timer.
func (b *BluetoothBackend) cancelScanTimer() {
	b.scanTimer.Cancel()
}

// handleDiscoveredDevice reacts to a device appearing during a scan: it merges
// the device (built straight from the signal's properties, no extra D-Bus call)
// into the device list and pushes a discovery event. The list is reconciled with
// BlueZ on the next real transition (connect/disconnect/pair) and when the scan
// stops.
func (b *BluetoothBackend) handleDiscoveredDevice(path dbusx.ObjectPath, props map[string]dbusx.Variant) {
	if !onAdapter(props) {
		return
	}
	device := deviceFromProps(props)
	if device.Address == "" {
		device.Address = addressFromPath(path)
	}
	if device.Address == "" {
		return
	}

	// Hold scanMu across the check and the updates so a concurrent StopScan can't
	// slip a device in after the scan is reported stopped.
	b.scanMu.Lock()
	defer b.scanMu.Unlock()
	if !b.GetStatus().Scanning {
		return
	}
	b.updateStatus(func(s *BluetoothStatus) {
		s.KnownDevices = upsertDevice(s.KnownDevices, device)
	})
	b.notifyDiscovered(device)
}

func (b *BluetoothBackend) notifyDiscovered(device BluetoothDevice) {
	select {
	case b.events <- events.Event{Type: events.TypeBluetoothDiscovered, Data: device}:
	default:
		logger.Warn("[bluetooth] event channel full, dropping %s event", events.TypeBluetoothDiscovered)
	}
}
