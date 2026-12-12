package systemd

import (
	"context"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/cache"
	"github.com/b0bbywan/go-odio-api/config"
	"github.com/b0bbywan/go-odio-api/events"
	"github.com/b0bbywan/go-odio-api/logger"
)

// New now takes the services list from the config
func New(ctx context.Context, config *config.SystemdConfig, buses *dbusx.Buses) (*SystemdBackend, error) {
	if config == nil || !config.Enabled {
		return nil, nil
	}

	if len(config.SystemServices) == 0 && len(config.UserServices) == 0 {
		logger.Debug("[systemd] no unit configured, disabling backend")
		return nil, nil
	}

	return &SystemdBackend{
		buses:  buses,
		ctx:    ctx,
		config: config,
		cache:  cache.New[[]Service](0), // TTL=0 = no expiration
		events: make(chan events.Event, 32),
	}, nil
}

// AddInternalUserUnits registers extra user units as internal: triggerable and
// state-tracked, but hidden from /services and service.updated events. Must be
// called before Start, since the listener snapshots the unit list then.
func (s *SystemdBackend) AddInternalUserUnits(names ...string) {
next:
	for _, name := range names {
		if name == "" {
			continue
		}
		for _, svc := range s.config.UserServices {
			if svc.Name == name {
				continue next // already configured; don't duplicate
			}
		}
		s.config.UserServices = append(s.config.UserServices, config.SystemdService{Name: name, Internal: true})
	}
}

// Start loads the initial cache and starts the listener
func (s *SystemdBackend) Start() error {
	logger.Debug("[systemd] starting backend (utmp=%v)", s.config.SupportsUTMP)

	if err := s.connect(); err != nil {
		return err
	}

	// Load the cache at startup
	services, err := s.ListServices()
	if err != nil {
		return err
	}

	// Start the listener for systemd changes
	s.listener = NewListener(s)
	if err := s.listener.Start(); err != nil {
		return err
	}
	s.listener.trackTransitional(services)

	logger.Info("[systemd] backend started successfully")
	return nil
}

// connect reaches the manager of each scope with units, internal ones
// included, so it waits for Start: the unit list is final by then.
func (s *SystemdBackend) connect() error {
	if len(s.config.SystemServices) > 0 {
		bus, err := s.buses.System()
		if err != nil {
			return err
		}
		s.sysManager = newManager(s.ctx, bus.Client(callTimeout), SYSTEMD_BUS_NAME)
	}

	if len(s.config.UserServices) > 0 {
		bus, err := s.buses.Session()
		if err != nil {
			return err
		}
		s.userManager = newManager(s.ctx, bus.Client(callTimeout), SYSTEMD_BUS_NAME)
		// Only user units are acted on, so only the user manager runs jobs.
		if err := s.userManager.watchJobs(); err != nil {
			return err
		}
	}
	return nil
}

// Close cleanly closes the connections and stops the listener
func (s *SystemdBackend) Close() {
	if s.listener != nil {
		s.listener.Stop()
		s.listener = nil
	}
	if s.sysManager != nil {
		s.sysManager.close()
		s.sysManager = nil
	}
	if s.userManager != nil {
		s.userManager.close()
		s.userManager = nil
	}
	close(s.events)
}

func (s *SystemdBackend) notify(e events.Event) {
	select {
	case s.events <- e:
	default:
		logger.Warn("[systemd] event channel full, dropping %s event", e.Type)
	}
}

// notifyService emits a service.updated event for a refreshed unit so other
// backends can react over the bus. Internal units are flagged so the SSE stream
// drops them.
func (s *SystemdBackend) notifyService(svc Service) {
	s.notify(events.Event{Type: events.TypeServiceUpdated, Data: svc, Internal: svc.Internal})
}

// Events returns the read-only event channel for this backend.
func (s *SystemdBackend) Events() <-chan events.Event { return s.events }

func (b *SystemdBackend) canExecute(name string, scope UnitScope) error {
	switch scope {
	case ScopeSystem:
		return &PermissionSystemError{Unit: name}
	case ScopeUser:
		if !b.listener.userWatched[name] {
			return &PermissionUserError{Unit: name}
		}
	}
	return nil
}

// Execute runs a mutating action on a systemd unit.
//
// SECURITY: All mutating actions are intentionally executed using the *user*
// systemd manager only. The system manager is strictly read-only
// in this backend and can not be used as is for start/stop/enable operations.
// This provides a structural safety guarantee, even in case of permission
// check regressions or future refactors.
func (s *SystemdBackend) Execute(
	name string,
	scope UnitScope,
	action unitActionFunc,
) error {
	if err := s.canExecute(name, scope); err != nil {
		return err
	}

	if err := action(s.userManager, name); err != nil {
		return err
	}

	return nil
}

func (s *SystemdBackend) ListServices() ([]Service, error) {
	// Check the cache first
	if services, ok := s.cache.Get(cacheKey); ok {
		logger.Debug("[systemd] returning %d units from cache", len(services))
		return services, nil
	}

	// Cache miss, load from D-Bus
	logger.Debug("[systemd] cache miss, loading units")
	out := make([]Service, 0, len(s.config.SystemServices)+len(s.config.UserServices))
	start := time.Now()

	sysSvcs, err := s.listServices(s.sysManager, ScopeSystem, s.config.SystemServices)
	if err != nil {
		logger.Warn("[systemd] failed to list system services: %v", err)
	}
	userSvcs, err := s.listServices(s.userManager, ScopeUser, s.config.UserServices)
	if err != nil {
		logger.Warn("[systemd] failed to list user services: %v", err)
	}
	elapsed := time.Since(start)

	out = append(out, sysSvcs...)
	out = append(out, userSvcs...)
	logger.Debug("[systemd] loaded %d units in %s", len(out), elapsed)

	// Update the cache
	s.cache.Set(cacheKey, out)

	return out, nil
}

// PublicServices returns the configured services minus internal ones, for the
// public /services listing.
func (s *SystemdBackend) PublicServices() ([]Service, error) {
	all, err := s.ListServices()
	if err != nil {
		return nil, err
	}
	public := make([]Service, 0, len(all))
	for _, svc := range all {
		if !svc.Internal {
			public = append(public, svc)
		}
	}
	return public, nil
}

// GetService retrieves a specific service from the cache
func (s *SystemdBackend) GetService(name string, scope UnitScope) (*Service, bool) {
	services, ok := s.cache.Get(cacheKey)
	if !ok {
		return nil, false
	}

	for _, svc := range services {
		if svc.Name == name && svc.Scope == scope {
			return &svc, true
		}
	}
	return nil, false
}

// UpdateService updates a specific service in the cache
func (s *SystemdBackend) UpdateService(updated Service) error {
	services, ok := s.cache.Get(cacheKey)
	if !ok {
		// If no cache, reload everything
		_, err := s.ListServices()
		return err
	}

	found := false
	for i, svc := range services {
		if svc.Name == updated.Name && svc.Scope == updated.Scope {
			services[i] = updated
			found = true
			break
		}
	}

	if !found {
		// Service not in cache, add it
		services = append(services, updated)
	}

	s.cache.Set(cacheKey, services)
	return nil
}

// RefreshService reloads a specific service from systemd and updates the cache.
// Its calls are bounded by callTimeout, not by ctx.
func (s *SystemdBackend) RefreshService(_ context.Context, name string, scope UnitScope) (*Service, error) {
	props, err := s.managerForScope(scope).unit(name).GetAll(SYSTEMD_UNIT_IFACE)
	if err != nil {
		logger.Debug("[systemd] failed to get %s unit properties: %v", name, err)
		props = nil
	}

	svc := serviceFromProps(name, scope, props)
	// URL, Open and Internal are config-derived, not D-Bus-derived, so
	// serviceFromProps can't know about them. Without this lookup, every
	// refresh wipes them.
	cfg := s.configured(name, scope)
	svc.URL, svc.Open, svc.Internal = cfg.URL, cfg.Open, cfg.Internal

	if err := s.UpdateService(svc); err != nil {
		logger.Debug("[systemd] failed to update %s: %v", name, err)
		return nil, err
	}

	return &svc, nil
}

// configured returns the config entry for this service, the zero value if
// it isn't in the configured list.
func (s *SystemdBackend) configured(name string, scope UnitScope) config.SystemdService {
	var configured []config.SystemdService
	switch scope {
	case ScopeSystem:
		configured = s.config.SystemServices
	case ScopeUser:
		configured = s.config.UserServices
	}
	for _, svc := range configured {
		if svc.Name == name {
			return svc
		}
	}
	return config.SystemdService{}
}

// IsInternal reports whether the unit is registered as internal.
func (s *SystemdBackend) IsInternal(name string, scope UnitScope) bool {
	if s == nil {
		return false
	}
	return s.configured(name, scope).Internal
}

func (s *SystemdBackend) listServices(
	m *manager,
	scope UnitScope,
	configured []config.SystemdService,
) ([]Service, error) {
	if m == nil {
		return nil, nil
	}
	names := make([]string, len(configured))
	byName := make(map[string]config.SystemdService, len(configured))
	for i, svc := range configured {
		names[i] = svc.Name
		byName[svc.Name] = svc
	}
	services := make([]Service, 0, len(names))
	var units []unitStatus
	if err := m.object().Store(&units, SYSTEMD_METHOD_LIST_UNITS_BY_NAMES, names); err != nil {
		return nil, err
	}

	for _, unit := range units {
		if loaded := unit.LoadState == "loaded"; loaded {
			svc := Service{
				Name:        unit.Name,
				Scope:       scope,
				ActiveState: unit.ActiveState,
				Running:     unit.SubState == "running",
				Exists:      loaded,
				URL:         byName[unit.Name].URL,
				Open:        byName[unit.Name].Open,
				Internal:    byName[unit.Name].Internal,
			}
			enabled, err := m.unit(unit.Name).Get(SYSTEMD_UNIT_IFACE, "UnitFileState")
			if err != nil {
				logger.Warn("[systemd] failed to get %s UnitFileState: %v", unit.Name, err)
			} else if state, ok := dbusx.Extract[string](enabled); ok {
				svc.Enabled = state == "enabled"
			}
			description, err := m.unit(unit.Name).Get(SYSTEMD_UNIT_IFACE, "Description")
			if err != nil {
				logger.Warn("[systemd] failed to get %s Description: %v", unit.Name, err)
			} else if desc, ok := dbusx.Extract[string](description); ok {
				svc.Description = desc
			}

			services = append(services, svc)
		}
	}

	return services, nil
}

func (s *SystemdBackend) EnableService(name string, scope UnitScope) error {
	logger.Debug("[systemd] enabling service %s/%s", scope, name)
	return s.Execute(name, scope, (*manager).enable)
}

func (s *SystemdBackend) DisableService(name string, scope UnitScope) error {
	logger.Debug("[systemd] disabling service %s/%s", scope, name)
	return s.Execute(name, scope, (*manager).disable)
}

func (s *SystemdBackend) StartService(name string, scope UnitScope) error {
	logger.Debug("[systemd] starting service %s/%s", scope, name)
	return s.Execute(name, scope, (*manager).start)
}

// TriggerUserUnit starts a user unit without waiting for completion; callers
// observe the run through service.updated events instead (see the upgrade
// backend). User scope only.
func (s *SystemdBackend) TriggerUserUnit(_ context.Context, name string) error {
	return s.Execute(name, ScopeUser, (*manager).trigger)
}

func (s *SystemdBackend) StopService(name string, scope UnitScope) error {
	logger.Debug("[systemd] stopping service %s/%s", scope, name)
	return s.Execute(name, scope, (*manager).stop)
}

func (s *SystemdBackend) RestartService(name string, scope UnitScope) error {
	logger.Debug("[systemd] restarting service %s/%s", scope, name)
	return s.Execute(name, scope, (*manager).restart)
}

func (s *SystemdBackend) managerForScope(scope UnitScope) *manager {
	if scope == ScopeUser {
		return s.userManager
	}
	return s.sysManager
}

// CacheUpdatedAt returns the last time the service cache was written to.
func (s *SystemdBackend) CacheUpdatedAt() time.Time {
	return s.cache.UpdatedAt()
}

// invalidateCache invalidates the entire cache (used if need to reload everything)
func (s *SystemdBackend) invalidateCache() {
	s.cache.Delete(cacheKey)
}

// InvalidateCache is the public API to invalidate the cache if necessary
func (s *SystemdBackend) InvalidateCache() {
	s.invalidateCache()
}
