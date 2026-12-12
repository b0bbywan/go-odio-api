package mpris

import (
	"context"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/b0bbywan/go-odio-api/backend/dbusx"
	"github.com/b0bbywan/go-odio-api/cache"
	"github.com/b0bbywan/go-odio-api/events"
)

// PlaybackStatus represents the current playback state
type PlaybackStatus string

// LoopStatus represents the current loop/repeat state
type LoopStatus string

// MPRISBackend manages connections to media players via MPRIS
type MPRISBackend struct {
	bus     *dbusx.Client
	conn    *dbus.Conn
	ctx     context.Context
	timeout time.Duration

	// Players cache: readers take lock-free immutable snapshots (nil = never
	// loaded); writers copy-on-write, serialized through updatePlayers.
	players   cache.Value[[]Player]
	playersMu sync.Mutex

	// listener for MPRIS changes
	listener *Listener

	// heartbeat to update Position of playing players
	heartbeat *Heartbeat

	events chan events.Event
}

// Listener listens to MPRIS changes via D-Bus signals
type Listener struct {
	backend *MPRISBackend
	sub     *dbusx.Subscription

	// Deduplication: last known state per player
	lastState   map[string]PlaybackStatus
	lastStateMu sync.RWMutex
}

// Player represents an MPRIS media player
type Player struct {
	backend    *MPRISBackend // Parent backend (not exported)
	conn       *dbus.Conn    // D-Bus connection (not exported)
	timeout    time.Duration // Timeout for D-Bus calls (not exported)
	uniqueName string        // Unique D-Bus connection name (e.g., :1.107)

	BusName string `json:"bus_name"`

	Identity            string            `json:"identity" dbus:"Identity" iface:"org.mpris.MediaPlayer2"`
	SupportedUriSchemes []string          `json:"-" dbus:"SupportedUriSchemes" iface:"org.mpris.MediaPlayer2"`
	PlaybackStatus      PlaybackStatus    `json:"playback_status" dbus:"PlaybackStatus" iface:"org.mpris.MediaPlayer2.Player"`
	LoopStatus          LoopStatus        `json:"loop_status,omitempty" dbus:"LoopStatus" iface:"org.mpris.MediaPlayer2.Player"`
	Shuffle             bool              `json:"shuffle,omitempty" dbus:"Shuffle" iface:"org.mpris.MediaPlayer2.Player"`
	Volume              *float64          `json:"volume,omitempty" dbus:"Volume" iface:"org.mpris.MediaPlayer2.Player"`
	Position            int64             `json:"position,omitempty" dbus:"Position" iface:"org.mpris.MediaPlayer2.Player"`
	PositionUpdatedAt   time.Time         `json:"position_updated_at"`
	Rate                float64           `json:"rate,omitempty" dbus:"Rate" iface:"org.mpris.MediaPlayer2.Player"`
	Metadata            map[string]string `json:"metadata,omitempty" dbus:"Metadata" iface:"org.mpris.MediaPlayer2.Player"`
	Capabilities        Capabilities      `json:"capabilities"`

	// No dbus:/iface: tags: TrackList is optional, loaded by a separate
	// non-fatal step outside the reflection loop whose GetAll failures are fatal.
	TracklistSupported bool    `json:"tracklist_supported"`
	CanEditTracks      bool    `json:"-"`
	Tracklist          []Track `json:"-"` // served by the dedicated /tracklist endpoint
}

// Track represents an entry in a player's tracklist
type Track struct {
	TrackID  string            `json:"track_id"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Capabilities represents the actions supported by a player
type Capabilities struct {
	CanPlay       bool `json:"can_play" dbus:"CanPlay"`
	CanPause      bool `json:"can_pause" dbus:"CanPause"`
	CanGoNext     bool `json:"can_go_next" dbus:"CanGoNext"`
	CanGoPrevious bool `json:"can_go_previous" dbus:"CanGoPrevious"`
	CanSeek       bool `json:"can_seek" dbus:"CanSeek"`
	CanControl    bool `json:"can_control" dbus:"CanControl"`
}

type positionUpdate struct {
	position  int64
	trackID   string
	emittedAt int64
}

// Request types for the API

type SeekRequest struct {
	Offset int64 `json:"offset"`
}

type PositionRequest struct {
	TrackID  string `json:"track_id,omitempty"` // optional; resolved from cache if empty
	Position int64  `json:"position"`
}

type VolumeRequest struct {
	Volume float64 `json:"volume"`
}

type LoopRequest struct {
	Loop string `json:"loop"`
}

type ShuffleRequest struct {
	Shuffle bool `json:"shuffle"`
}

type TracklistResponse struct {
	CanEditTracks bool    `json:"can_edit_tracks"`
	Tracks        []Track `json:"tracks"`
}

type AddTrackRequest struct {
	Uri          string `json:"uri"`
	AfterTrack   string `json:"after_track,omitempty"` // empty = append at end
	SetAsCurrent bool   `json:"set_as_current,omitempty"`
}
