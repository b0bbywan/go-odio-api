package systemd

import (
	"context"
	"sync"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/cache"
	"github.com/b0bbywan/go-odio-api/config"
	"github.com/b0bbywan/go-odio-api/events"
)

// Listener listens for systemd changes via D-Bus signals
type Listener struct {
	backend      *SystemdBackend
	ctx          context.Context
	cancel       context.CancelFunc
	subs         []*dbusx.Subscription
	supportsUTMP bool

	// Deduplication: last known state per service/scope
	lastState   map[string]string
	lastStateMu sync.RWMutex

	// User units watched to a stable state; true = an event came in since.
	watching map[string]bool
	watchMu  sync.Mutex
}

type UnitScope string

const (
	ScopeSystem UnitScope = "system"
	ScopeUser   UnitScope = "user"

	SYSTEMD_BUS_NAME      = "org.freedesktop.systemd1"
	SYSTEMD_PATH          = "/org/freedesktop/systemd1"
	SYSTEMD_UNIT_IFACE    = SYSTEMD_BUS_NAME + ".Unit"
	SYSTEMD_MANAGER_IFACE = SYSTEMD_BUS_NAME + ".Manager"

	SYSTEMD_METHOD_START_UNIT          = SYSTEMD_MANAGER_IFACE + ".StartUnit"
	SYSTEMD_METHOD_STOP_UNIT           = SYSTEMD_MANAGER_IFACE + ".StopUnit"
	SYSTEMD_METHOD_RESTART_UNIT        = SYSTEMD_MANAGER_IFACE + ".RestartUnit"
	SYSTEMD_METHOD_ENABLE_UNIT_FILES   = SYSTEMD_MANAGER_IFACE + ".EnableUnitFiles"
	SYSTEMD_METHOD_DISABLE_UNIT_FILES  = SYSTEMD_MANAGER_IFACE + ".DisableUnitFiles"
	SYSTEMD_METHOD_RELOAD              = SYSTEMD_MANAGER_IFACE + ".Reload"
	SYSTEMD_METHOD_LIST_UNITS_BY_NAMES = SYSTEMD_MANAGER_IFACE + ".ListUnitsByNames"

	SYSTEMD_UNIT_PATH_PREFIX = SYSTEMD_PATH + "/unit/"

	// callTimeout bounds each D-Bus call; config.Timeout is how long a unit
	// may take to settle, not a call.
	callTimeout = 5 * time.Second
)

type SystemdBackend struct {
	buses       *dbusx.Buses
	sysManager  *manager
	userManager *manager
	ctx         context.Context
	config      *config.SystemdConfig // Comes from the config

	// permanent cache (no expiration)
	cache cache.Value[[]Service]

	// listener for systemd changes
	listener *Listener

	events chan events.Event
}

// manager is the systemd Manager of one scope, reached as dest through client,
// and the jobs it runs that a caller waits on. ctx is the backend's: shutdown
// ends those waits whatever the unit, oneshots included.
type manager struct {
	ctx    context.Context
	client *dbusx.Client
	dest   string

	jobsMu sync.Mutex
	jobs   map[dbusx.ObjectPath]chan struct{}
	sub    *dbusx.Subscription
}

// unitStatus is one entry of ListUnitsByNames' a(ssssssouso) reply.
type unitStatus struct {
	Name        string
	Description string
	LoadState   string
	ActiveState string
	SubState    string
	Followed    string
	Path        dbusx.ObjectPath
	JobID       uint32
	JobType     string
	JobPath     dbusx.ObjectPath
}

type Service struct {
	Name        string          `json:"name"`
	Scope       UnitScope       `json:"scope"`
	ActiveState string          `json:"active_state,omitempty"`
	Running     bool            `json:"running"`
	Enabled     bool            `json:"enabled"`
	Exists      bool            `json:"exists"`
	Description string          `json:"description,omitempty"`
	URL         string          `json:"url,omitempty"`
	Open        config.OpenMode `json:"open,omitempty"`
	Internal    bool            `json:"-"` // triggerable but hidden from listings/events
}

type unitActionFunc func(m *manager, name string) error

type PermissionSystemError struct {
	Unit string
}

func (e *PermissionSystemError) Error() string {
	return "can not act on system units: " + e.Unit
}

type PermissionUserError struct {
	Unit string
}

func (e *PermissionUserError) Error() string {
	return "cannot act on unmanaged user unit: " + e.Unit
}

type UnknownUnitError struct {
	Unit string
}

func (e *UnknownUnitError) Error() string {
	return "unknown unit"
}
