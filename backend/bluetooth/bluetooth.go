package bluetooth

import (
	"context"
	"fmt"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/config"
	"github.com/b0bbywan/go-odio-api/events"
	"github.com/b0bbywan/go-odio-api/logger"
)

// New creates a new Bluetooth backend
func New(ctx context.Context, cfg *config.BluetoothConfig, buses *dbusx.Buses) (*BluetoothBackend, error) {
	if cfg == nil || !cfg.Enabled {
		return nil, nil
	}

	bus, err := buses.System()
	if err != nil {
		return nil, err
	}
	backend := BluetoothBackend{
		bus:            bus.Client(cfg.Timeout),
		ctx:            ctx,
		pairingTimeout: cfg.PairingTimeout,
		idleTimeout:    cfg.IdleTimeout,
		scanTimeout:    cfg.ScanTimeout,
		powerOnStart:   cfg.PowerOnStart,
		events:         make(chan events.Event, 16),
	}

	if err = backend.CheckBluetoothSupport(); err != nil {
		logger.Error("[bluetooth] Not Supported")
		backend.Close()
		return nil, nil
	}

	backend.syncAdapterState()
	return &backend, nil
}

// Start powers the adapter up when configured to. As the machine comes up the
// radio may not be ready yet — bluetoothd still starting, the controller still
// soft-blocked by rfkill — so a failed attempt keeps retrying in the
// background instead of taking the process down.
func (b *BluetoothBackend) Start() error {
	if !b.powerOnStart {
		return nil
	}
	b.startPowerOn(b.PowerUp, powerRetryInterval)
	return nil
}

// powerRetryInterval is how long to wait between attempts to power the
// adapter up at start.
const powerRetryInterval = 5 * time.Second

// startPowerOn tries powerUp once; a failure retries every `every` until it
// succeeds or the backend closes.
func (b *BluetoothBackend) startPowerOn(powerUp func() error, every time.Duration) {
	err := powerUp()
	if err == nil {
		return
	}
	logger.Warn("[bluetooth] power on start: %v, retrying until the adapter is ready", err)
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-b.ctx.Done():
				return
			case <-t.C:
				if err := powerUp(); err != nil {
					logger.Debug("[bluetooth] power on start: %v", err)
					continue
				}
				logger.Info("[bluetooth] adapter powered on at start")
				return
			}
		}
	}()
}

func (b *BluetoothBackend) syncAdapterState() {
	powered := b.isAdapterOn()
	pairable := b.isPairable()
	discoverable := b.isDiscoverable()

	b.updateStatus(func(s *BluetoothStatus) {
		s.Powered = powered
		s.Pairable = pairable
		s.Discoverable = discoverable
	})
	logger.Info("[bluetooth] backend started (powered=%v pairable=%v discoverable=%v)", powered, pairable, discoverable)

	b.startListener()
	if powered {
		b.refreshDevices()
		b.checkAndStartIdleTimer()
	}
}

func (b *BluetoothBackend) PowerUp() error {
	if powered := b.isAdapterOn(); powered {
		return nil
	}

	unblockIfSoftBlocked()

	if err := b.PowerOnAdapter(true); err != nil {
		return err
	}

	if err := b.SetDiscoverableAndPairable(false); err != nil {
		return err
	}

	// status and refresh follow the Powered=true signal.
	logger.Info("[bluetooth] Bluetooth ready to connect to already known devices")
	return nil
}

func (b *BluetoothBackend) startListener() {
	listener, err := b.bus.Subscribe(b.onSignal,
		dbusx.Match{Interface: dbusx.DBUS_PROP_IFACE, Member: dbusx.DBUS_PROP_CHANGED, Arg0: BLUETOOTH_ADAPTER},
		dbusx.Match{Interface: dbusx.DBUS_PROP_IFACE, Member: dbusx.DBUS_PROP_CHANGED, Arg0: BLUETOOTH_DEVICE},
		dbusx.Match{Sender: BLUETOOTH_PREFIX, Interface: DBUS_OBJ_MANAGER, Member: "InterfacesAdded"},
	)
	if err != nil {
		logger.Warn("[bluetooth] failed to start listener: %v", err)
		return
	}
	b.listener = listener
}

func (b *BluetoothBackend) stopListener() {
	if b.listener != nil {
		b.listener.Close()
		b.listener = nil
	}
}

func (b *BluetoothBackend) PowerDown() error {
	if powered := b.isAdapterOn(); !powered {
		return nil
	}
	if err := b.PowerOffAdapter(); err != nil {
		return err
	}
	logger.Info("[bluetooth] Powered down")
	return nil
}

// PowerOffAdapter powers the adapter down; the status reset follows the
// Powered=false signal.
func (b *BluetoothBackend) PowerOffAdapter() error {
	// BlueZ stops discovery on its own when off; just cancel the auto-stop timer
	// rather than going through the user-facing StopScan (refresh, idle re-arm).
	b.scanMu.Lock()
	b.cancelScanTimer()
	b.scanMu.Unlock()

	return b.PowerOnAdapter(false)
}

// cleanupPoweredState resets the in-memory status to off; refreshDevices
// repopulates KnownDevices on the next power-up.
func (b *BluetoothBackend) cleanupPoweredState() {
	b.updateStatus(func(s *BluetoothStatus) {
		s.Powered = false
		s.Discoverable = false
		s.Pairable = false
		s.PairingActive = false
		s.PairingUntil = nil
		s.Scanning = false
		s.KnownDevices = nil
	})
}

func (b *BluetoothBackend) NewPairing() error {
	// Prevent resetting BlueZ timeouts on an already-active pairing session
	if b.isDiscoverable() {
		logger.Info("[bluetooth] pairing already in progress")
		return nil
	}

	// RegisterAgent
	if err := b.registerAgent(); err != nil {
		if dbusErr, ok := err.(*dbusx.Error); ok && dbusErr.Name == "org.bluez.Error.AlreadyExists" {
			logger.Info("[bluetooth] agent already registered")
		} else {
			logger.Warn("[bluetooth] failed to register agent: %v", err)
			return err
		}
	}

	// Bluetooth ON
	if powered := b.isAdapterOn(); !powered {
		unblockIfSoftBlocked()
		if err := b.PowerOnAdapter(true); err != nil {
			return err
		}
		// status and refresh follow the resulting Powered=true signal.
	}

	// Set BlueZ native timeouts
	if err := b.SetTimeOut(DISCOVERABLE_TIMEOUT); err != nil {
		return err
	}

	if err := b.SetTimeOut(PAIRABLE_TIMEOUT); err != nil {
		return err
	}

	// Enable pairing mode
	if err := b.SetDiscoverableAndPairable(true); err != nil {
		return err
	}

	pairingUntil := time.Now().Add(b.pairingTimeout)
	b.updateStatus(func(s *BluetoothStatus) {
		s.Powered = true
		s.PairingActive = true
		s.PairingUntil = &pairingUntil
	})

	logger.Info("[bluetooth] Bluetooth pairing mode enabled")
	return nil
}

// isDeviceBonded reports whether we still hold the device's pairing key, read
// from the cached device list — the same Bonded flag the UI shows, so the
// connect decision matches what the user saw. A bonded device reconnects
// without the adapter being pairable; only a new bond needs the pairable window.
func (b *BluetoothBackend) isDeviceBonded(address string) bool {
	for _, d := range b.GetStatus().KnownDevices {
		if d.Address == address {
			return d.Bonded
		}
	}
	return false
}

// Connect opens an outbound connection to a device by address and blocks until
// BlueZ answers, so the caller gets the real outcome. BlueZ may take a few
// seconds and trigger pairing; the device's Connected state also propagates
// through bluetooth.updated events from the listener.
func (b *BluetoothBackend) Connect(address string) error {
	if err := validateAddress(address); err != nil {
		return err
	}
	path := devicePath(address)
	logger.Info("[bluetooth] connecting to %s", address)
	// An unbonded target needs a fresh bond, so open the pairable window for the
	// connect only. A bonded device already has its key and reconnects without
	// the adapter ever being pairable. If pairing mode is already active the
	// adapter is pairable and the pairing-mode machinery owns that flag — leave
	// it alone, or disabling it here would cancel the user's pairing session.
	if !b.isDeviceBonded(address) && !b.GetStatus().PairingActive {
		if err := b.SetPairable(true); err != nil {
			logger.Warn("[bluetooth] failed to enable pairable before connect: %v", err)
		}
		defer func() {
			// Pairing mode may have started during the (seconds-long) connect; if
			// so it now owns Pairable, so don't pull it out from under it.
			if b.GetStatus().PairingActive {
				return
			}
			if err := b.SetPairable(false); err != nil {
				logger.Warn("[bluetooth] failed to disable pairable after connect: %v", err)
			}
		}()
	}
	if err := b.connectDevice(path); err != nil {
		logger.Warn("[bluetooth] failed to connect to %s: %v", address, err)
		return fmt.Errorf("could not connect to %s: %w", address, err)
	}
	if !b.trustDevice(path) {
		logger.Warn("[bluetooth] connected to %s but failed to trust it", address)
	}
	logger.Info("[bluetooth] connected to %s", address)
	// We have a target now; stop any active scan to free the adapter.
	if err := b.StopScan(); err != nil {
		logger.Warn("[bluetooth] failed to stop scan after connect: %v", err)
	}
	return nil
}

// Disconnect tears down the connection to a device by address.
func (b *BluetoothBackend) Disconnect(address string) error {
	if err := validateAddress(address); err != nil {
		return err
	}
	if err := b.disconnectDevice(devicePath(address)); err != nil {
		logger.Warn("[bluetooth] failed to disconnect %s: %v", address, err)
		return fmt.Errorf("could not disconnect from %s: %w", address, err)
	}
	return nil
}

// onSignal dispatches PropertiesChanged (adapter/device) and InterfacesAdded
// (scan discovery) signals to their handlers.
func (b *BluetoothBackend) cancelIdleTimer() {
	if b.idleTimer.Cancel() {
		logger.Info("[bluetooth] idle timer cancelled")
	}
}

func (b *BluetoothBackend) checkAndStartIdleTimer() {
	if !b.GetStatus().Powered {
		return
	}
	if b.hasConnectedDevices() {
		logger.Debug("[bluetooth] still has connected devices, skipping idle timer")
		return
	}

	armed := b.idleTimer.Start(b.idleTimeout, func() {
		logger.Info("[bluetooth] idle timeout reached after %v, powering down", b.idleTimeout)
		if err := b.PowerOffAdapter(); err != nil {
			logger.Warn("[bluetooth] failed to power down: %v", err)
		}
	})
	if armed {
		logger.Info("[bluetooth] idle timer started (%v)", b.idleTimeout)
	}
}

func (b *BluetoothBackend) Close() {
	b.unregisterAgent()
	if err := b.PowerDown(); err != nil {
		logger.Warn("[bluetooth] Failed power off adapter at shutdown: %v", err)
	}
	b.stopListener()
}

func (b *BluetoothBackend) GetStatus() BluetoothStatus {
	return b.statusCache.Load()
}

func (b *BluetoothBackend) updateStatus(fn func(*BluetoothStatus)) {
	status := b.statusCache.Load()
	fn(&status)
	b.statusCache.Store(status)
	b.notify(status)
}

func (b *BluetoothBackend) notify(status BluetoothStatus) {
	select {
	case b.events <- events.Event{Type: events.TypeBluetoothUpdated, Data: status}:
	default:
		logger.Warn("[bluetooth] event channel full, dropping %s event", events.TypeBluetoothUpdated)
	}
}

func (b *BluetoothBackend) Events() <-chan events.Event {
	return b.events
}

// refreshDevices rebuilds the device list from BlueZ. Skipped when powered off.
func (b *BluetoothBackend) refreshDevices() {
	if b.bus == nil {
		return
	}
	if !b.GetStatus().Powered {
		return
	}
	devices, err := b.listDevices()
	if err != nil {
		logger.Warn("[bluetooth] failed to list devices: %v", err)
		return
	}
	b.updateStatus(func(s *BluetoothStatus) {
		s.KnownDevices = devices
	})
}

// GetDevices returns the current device list.
func (b *BluetoothBackend) GetDevices() []BluetoothDevice {
	devices := b.GetStatus().KnownDevices
	if devices == nil {
		return []BluetoothDevice{}
	}
	return devices
}

func (b *BluetoothBackend) registerAgent() error {
	if b.agent != nil {
		return nil
	}

	agent := bluezAgent{backend: b}
	if err := b.bus.Export(&agent, agent.Path(), agent.Interface()); err != nil {
		return err
	}

	manager := b.object(BLUEZ_PATH)
	if err := b.RequestNoInputOutputAgent(manager); err != nil {
		return err
	}

	b.agent = &agent
	logger.Info("[bluetooth] agent successfully registered")
	return nil
}
