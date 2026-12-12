package systemd

import (
	"context"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/logger"
)

func NewListener(backend *SystemdBackend) *Listener {
	ctx, cancel := context.WithCancel(backend.ctx)

	// Map for fast filtering
	sysWatched := make(map[string]bool, len(backend.config.SystemServices))
	for _, svc := range backend.config.SystemServices {
		sysWatched[svc.Name] = true
	}

	userWatched := make(map[string]bool, len(backend.config.UserServices))
	for _, svc := range backend.config.UserServices {
		userWatched[svc.Name] = true
	}

	return &Listener{
		backend:      backend,
		ctx:          ctx,
		cancel:       cancel,
		sysWatched:   sysWatched,
		userWatched:  userWatched,
		supportsUTMP: backend.config.SupportsUTMP,
		lastState:    make(map[string]string),
	}
}

// Start subscribes to systemd's D-Bus signals on the shared buses
func (l *Listener) Start() error {
	if err := l.startScope(ScopeSystem, l.sysWatched); err != nil {
		return err
	}

	// In headless mode, use fsnotify instead of D-Bus for user services
	if !l.supportsUTMP {
		if err := l.StartFSNotifier(); err != nil {
			l.Stop()
			return err
		}
	} else {
		if err := l.startScope(ScopeUser, l.userWatched); err != nil {
			l.Stop()
			return err
		}
	}

	return nil
}

func (l *Listener) startScope(scope UnitScope, watched map[string]bool) error {
	if len(watched) == 0 {
		logger.Debug("[systemd] no units configured for %s scope, skipping listener", scope)
		return nil
	}

	var bus *dbusx.Bus
	var err error
	switch scope {
	case ScopeSystem:
		bus, err = l.backend.buses.System()
	case ScopeUser:
		bus, err = l.backend.buses.Session()
	}
	if err != nil {
		return err
	}

	sub, err := bus.Client(l.backend.config.Timeout).Subscribe(
		func(sig *dbus.Signal) { l.handleSignal(sig, scope) },
		// checkUnit only reads SubState, a property of the Unit interface.
		dbusx.Match{
			Sender:        SYSTEMD_BUS_NAME,
			PathNamespace: SYSTEMD_PATH,
			Interface:     dbusx.DBUS_PROP_IFACE,
			Member:        dbusx.DBUS_PROP_CHANGED,
			Arg0:          SYSTEMD_UNIT_IFACE,
		},
	)
	if err != nil {
		return err
	}
	l.subs = append(l.subs, sub)

	logger.Info("[systemd] %s listener started (D-Bus signal-based)", scope)
	return nil
}

func (l *Listener) checkUnit(sig *dbus.Signal, scope UnitScope) (string, bool) {
	// Extract unit name from the path
	unitName := unitNameFromPath(sig.Path)
	if unitName == "" {
		return unitName, false
	}

	// Filter: only monitored services
	if !l.Watched(unitName, scope) {
		return unitName, false
	}

	// Extract SubState from changed properties (PropertiesChanged signals)
	if len(sig.Body) < 2 {
		return unitName, false
	}
	changed, ok := sig.Body[1].(map[string]dbus.Variant)
	if !ok {
		return unitName, false
	}

	subStateVar, hasSubState := changed["SubState"]
	if !hasSubState {
		return unitName, false
	}
	subState, ok := subStateVar.Value().(string)
	if !ok {
		return unitName, false
	}

	// Deduplication: ignore if same state as previously
	key := stateKey(unitName, scope)
	l.lastStateMu.RLock()
	lastState := l.lastState[key]
	l.lastStateMu.RUnlock()

	if lastState == subState {
		return unitName, false
	}

	// Update the last known state
	l.lastStateMu.Lock()
	l.lastState[key] = subState
	l.lastStateMu.Unlock()

	logger.Debug("[systemd] unit changed: %s/%s -> %s", scope, unitName, subState)
	return unitName, true
}

func (l *Listener) Watched(unitName string, scope UnitScope) bool {
	switch scope {
	case ScopeSystem:
		return l.sysWatched[unitName]
	case ScopeUser:
		return l.userWatched[unitName]
	default:
		return false
	}
}

func (l *Listener) handleSignal(sig *dbus.Signal, scope UnitScope) {
	unitName, ok := l.checkUnit(sig, scope)
	if !ok {
		return
	}
	svc, err := l.backend.RefreshService(l.ctx, unitName, scope)
	if err != nil {
		logger.Error("[systemd] failed to refresh service %s/%s: %v", scope, unitName, err)
		return
	}
	l.backend.notifyService(*svc)
}

// Stop stops the listener
func (l *Listener) Stop() {
	logger.Info("[systemd] stopping listener")
	l.cancel()
	for _, sub := range l.subs {
		sub.Close()
	}
	l.subs = nil
	logger.Debug("[systemd] listener stopped")
}
