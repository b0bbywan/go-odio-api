package ui

import (
	"strings"
	"time"
)

// ============================================================================
// API Response Types (matching JSON API responses)
// ============================================================================

// PowerStatus is the response from /power
type PowerStatus struct {
	Reboot           bool     `json:"reboot"`
	PowerOff         bool     `json:"power_off"`
	RebootRequired   bool     `json:"reboot_required"`
	RebootRequiredBy []string `json:"reboot_required_by"`
}

// RebootTitle is the reboot button tooltip, naming what asks for a reboot.
func (p PowerStatus) RebootTitle() string {
	switch {
	case !p.RebootRequired:
		return "Reboot"
	case len(p.RebootRequiredBy) == 0:
		return "Reboot required"
	default:
		return "Reboot required (" + strings.Join(p.RebootRequiredBy, ", ") + ")"
	}
}

// ServerInfo represents the response from /server
type ServerInfo struct {
	Hostname   string   `json:"hostname"`
	OSPlatform string   `json:"os_platform"`
	OSVersion  string   `json:"os_version"`
	APISW      string   `json:"api_sw"`
	APIVersion string   `json:"api_version"`
	Backends   Backends `json:"backends"`
}

// Backends indicates which backends are enabled
type Backends struct {
	Bluetooth  bool `json:"bluetooth"`
	Input      bool `json:"input"`
	MPRIS      bool `json:"mpris"`
	Power      bool `json:"power"`
	PulseAudio bool `json:"pulseaudio"`
	Systemd    bool `json:"systemd"`
	Upgrade    bool `json:"upgrade"`
	Zeroconf   bool `json:"zeroconf"`
}

// UpgradeStatus is the GET /upgrade payload: the detector's contract fields plus
// the live run state. Free detector fields ride under "extra" server-side and
// are unused here. Latest is empty when no detection has run yet.
type UpgradeStatus struct {
	Current          string      `json:"current"`
	Latest           string      `json:"latest"`
	UpgradeAvailable bool        `json:"upgrade_available"`
	CheckedAt        time.Time   `json:"checked_at"`
	Run              *UpgradeRun `json:"run"`
	CanCheck         bool        `json:"can_check"`
	CanUpgrade       bool        `json:"can_upgrade"`
}

// UpgradeRun is the run snapshot: the verdict is the state itself — "idle"
// (none or last succeeded), "running", or "failed". Percent is nil until the
// script streams it (e.g. after an odio-api restart mid-run), which the badge
// shows as an indeterminate ring.
type UpgradeRun struct {
	State   string `json:"state"`
	Percent *int   `json:"percent"`
	Step    string `json:"step"`
}

func (r *UpgradeRun) HasPercent() bool { return r != nil && r.Percent != nil }

func (r *UpgradeRun) PercentValue() int {
	if !r.HasPercent() {
		return 0
	}
	return *r.Percent
}

// RingOffset is the stroke-dashoffset for a circumference-100 ring.
func (r *UpgradeRun) RingOffset() int { return 100 - r.PercentValue() }

// Known reports whether a detection result is available to display.
func (u *UpgradeStatus) Known() bool {
	return u != nil && u.Latest != ""
}

// Running reports whether an upgrade is in flight.
func (u *UpgradeStatus) Running() bool {
	return u != nil && u.Run != nil && u.Run.State == "running"
}

// Failed reports whether the last run ended unsuccessfully. The badge shows it
// until the next run, which lets the user retry.
func (u *UpgradeStatus) Failed() bool {
	return u != nil && u.Run != nil && u.Run.State == "failed"
}

// Checkable / Upgradeable report whether the matching trigger is available, so
// the badge offers an action only when the backend can honour it.
func (u *UpgradeStatus) Checkable() bool   { return u != nil && u.CanCheck }
func (u *UpgradeStatus) Upgradeable() bool { return u != nil && u.CanUpgrade }

// CheckedAtLabel is the last-check time for the badge tooltip, in local time,
// or empty when no detection has run.
func (u *UpgradeStatus) CheckedAtLabel() string {
	if u == nil || u.CheckedAt.IsZero() {
		return ""
	}
	return u.CheckedAt.Local().Format("02 Jan 2006, 15:04")
}

// InputDevice is a handled remote from GET /input.
type InputDevice struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	State string `json:"state"`
}

func (d InputDevice) Active() bool { return d.State == "active" }

// Denied reports a remote that is handled but not readable.
func (d InputDevice) Denied() bool { return d.State == "denied" }

// Title is the badge tooltip of the remote.
func (d InputDevice) Title() string {
	title := d.Name + " (" + d.Kind + ")"
	if !d.Active() {
		title += " · " + d.State
	}
	return title
}

// InputStatus is the GET /input payload; the bindings are unused here.
type InputStatus struct {
	Devices []InputDevice `json:"devices"`
}

// Remotes is the device list, nil-safe for the badge template.
func (s *InputStatus) Remotes() []InputDevice {
	if s == nil {
		return nil
	}
	return s.Devices
}

// PlayerCapabilities represents what transport actions a player supports
type PlayerCapabilities struct {
	CanPlay       bool `json:"can_play"`
	CanPause      bool `json:"can_pause"`
	CanGoNext     bool `json:"can_go_next"`
	CanGoPrevious bool `json:"can_go_previous"`
	CanSeek       bool `json:"can_seek"`
	CanControl    bool `json:"can_control"`
}

// Player represents an MPRIS player from /players
type Player struct {
	Name               string             `json:"bus_name"` // API returns "bus_name", not "name"
	Identity           string             `json:"identity"` // human-readable name from MPRIS (e.g. "Chrome", "Spotify")
	Metadata           map[string]string  `json:"metadata"`
	Status             string             `json:"playback_status"` // API returns "playback_status", not "status"
	Position           int64              `json:"position"`
	PositionUpdatedAt  time.Time          `json:"position_updated_at"`
	Rate               float64            `json:"rate"`
	Volume             *float64           `json:"volume"`
	Shuffle            bool               `json:"shuffle"`     // omitted by backend when false (omitempty)
	LoopStatus         *string            `json:"loop_status"` // pointer: nil ⇒ player doesn't expose LoopStatus
	Capabilities       PlayerCapabilities `json:"capabilities"`
	TracklistSupported bool               `json:"tracklist_supported"`
}

// Track represents an entry from /players/{name}/tracklist
type Track struct {
	TrackID  string            `json:"track_id"`
	Metadata map[string]string `json:"metadata"`
}

// TracklistResponse is the GET /players/{name}/tracklist payload
type TracklistResponse struct {
	CanEditTracks bool    `json:"can_edit_tracks"`
	Tracks        []Track `json:"tracks"`
}

// AudioOutput represents a PulseAudio/PipeWire sink from /audio
type AudioOutput struct {
	Index       uint32  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Nick        string  `json:"nick,omitempty"`
	Muted       bool    `json:"muted"`
	Volume      float64 `json:"volume"`
	State       string  `json:"state"`
	Default     bool    `json:"default"`
	Driver      string  `json:"driver,omitempty"`
	ActivePort  string  `json:"active_port,omitempty"`
	IsNetwork   bool    `json:"is_network,omitempty"`
}

// AudioClient represents a PulseAudio sink input from /audio
type AudioClient struct {
	Index       uint32  `json:"index"`
	Name        string  `json:"name"`
	Application string  `json:"app"` // API returns "app", not "application"
	Volume      float64 `json:"volume"`
	Muted       bool    `json:"muted"`
	Corked      bool    `json:"corked"`
}

// ProcessingFeature is a server processing toggle from /audio. State is
// "active", "disabled" or "error", Error its reason.
type ProcessingFeature struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

var processingMeta = map[string]struct{ label, icon string }{
	"mono":              {"Mono downmix", "mono"},
	"network_sink":      {"Network audio sink", "share"},
	"zeroconf_discover": {"Discover network sinks", "radio"},
}

func (f ProcessingFeature) Label() string {
	if m, ok := processingMeta[f.Name]; ok {
		return m.label
	}
	return f.Name
}

func (f ProcessingFeature) Icon() string {
	return processingMeta[f.Name].icon
}

// Service represents a systemd service from /services
type Service struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	LoadState   string `json:"load_state"`
	ActiveState string `json:"active_state"`
	SubState    string `json:"sub_state"`
	Scope       string `json:"scope"` // "system" or "user"
	URL         string `json:"url,omitempty"`
	Open        string `json:"open,omitempty"`
}

// BluetoothDevice represents a Bluetooth device from /bluetooth
type BluetoothDevice struct {
	Address   string `json:"address"`
	Name      string `json:"name"`
	Paired    bool   `json:"paired"`
	Bonded    bool   `json:"bonded"`
	Trusted   bool   `json:"trusted"`
	Connected bool   `json:"connected"`
}

// Label is the display label: the name, falling back to the address. Used as
// both the sort key and the rendered label so the two never diverge.
func (d BluetoothDevice) Label() string {
	if d.Name != "" {
		return d.Name
	}
	return d.Address
}

// BluetoothStatus represents the current Bluetooth state from /bluetooth
type BluetoothStatus struct {
	Powered       bool              `json:"powered"`
	Discoverable  bool              `json:"discoverable"`
	Pairable      bool              `json:"pairable"`
	PairingActive bool              `json:"pairing_active"`
	PairingUntil  *time.Time        `json:"pairing_until,omitempty"`
	Scanning      bool              `json:"scanning"`
	KnownDevices  []BluetoothDevice `json:"known_devices,omitempty"`
}

// ============================================================================
// View Models (for template rendering)
// ============================================================================

// DashboardView is the main view model for the dashboard page
type DashboardView struct {
	Title      string
	ServerInfo *ServerInfo
	Players    []PlayerView
	Audio      *AudioView
	Services   []ServiceView
	Bluetooth  *BluetoothView
	Upgrade    *UpgradeStatus
	Input      *InputStatus
	Power      *PowerStatus
	Admin      AdminLink
}

// PlayerView is a view-optimized version of Player for templates
type PlayerView struct {
	Name        string // Full bus_name for API endpoints (e.g., org.mpris.MediaPlayer2.spotify)
	DisplayName string // Truncated name for display (e.g., spotify)
	Artist      string
	Title       string
	Album       string
	ArtUrl      string   // Cover art proxy path (/players/{name}/cover), empty if unavailable
	State       string   // "playing", "paused", "stopped"
	Volume      *float64 // Volume level 0.0-1.0
	CanPlay     bool
	CanPause    bool
	CanNext     bool
	CanPrev     bool
	CanStop     bool // alias for CanControl on the API side
	// Shuffle / repeat — visibility is gated on LoopStatus presence: most
	// players that expose LoopStatus also expose Shuffle, and the backend's
	// omitempty on Shuffle prevents reliable detection on its own.
	CanShuffle bool
	Shuffle    bool
	CanLoop    bool
	LoopStatus string // "None", "Track", "Playlist" — empty when CanLoop is false
	// Seeker fields
	Position          int64   // Current position in microseconds (as of PositionUpdatedAt)
	Duration          int64   // Track duration in microseconds (from mpris:length)
	Rate              float64 // Playback rate (1.0 = normal speed)
	CanSeek           bool
	PositionUpdatedAt string // RFC3339 timestamp of the last per-player position write
	// Tracklist — empty when the player doesn't expose one
	Tracks        []TrackView
	CanEditTracks bool
}

// ShowTracklist reports whether the tracklist view is worth a toggle:
// a list of 0 or 1 track offers nothing over the cover.
func (v PlayerView) ShowTracklist() bool { return len(v.Tracks) >= 2 }

// TrackView is a view-optimized tracklist entry for templates
type TrackView struct {
	Ref     string // %2F-encoded full track ID, used as the API path reference
	Label   string // track title, falling back to the ID's last segment
	Artist  string
	Current bool // matches the player's mpris:trackid
}

// MultiOutputMember mirrors the API's group membership: one checked output
// and its delay in milliseconds.
type MultiOutputMember struct {
	Sink        string `json:"sink"`
	DelayMs     int    `json:"delay_ms"`
	Description string `json:"description,omitempty"`
}

// MultiOutputRow is one output's line in the group panel: every existing
// output, plus every checked output that is away — grey, but still checked.
type MultiOutputRow struct {
	Sink      string
	Label     string
	DelayMs   int
	Checked   bool
	Available bool
	Volume    float64
	Muted     bool
}

// MultiOutputView is the group panel: its sink and the rows to render.
type MultiOutputView struct {
	Sink  string
	Rows  []MultiOutputRow
	Count int // checked outputs, for the summary
}

// multiOutputPayload is the API's multi_output object from GET /audio.
type multiOutputPayload struct {
	Sink    string              `json:"sink"`
	Outputs []MultiOutputMember `json:"outputs"`
}

// AudioView holds the combined audio state from GET /audio
type AudioView struct {
	Kind        string       // "pulseaudio" or "pipewire"
	DefaultSink *AudioOutput // the output with default=true
	Clients     []AudioClient
	Outputs     []AudioOutput
	Processing  []ProcessingFeature // nil when odio manages no processing
	MultiOutput *MultiOutputView    // the always-on group
}

// ServiceView is a view-optimized version of Service for templates
type ServiceView struct {
	Name        string
	Description string
	Active      bool
	State       string
	IsUser      bool   // true if scope is "user", false if "system"
	URL         string // optional, may be ":port" / "/path" / full URL — resolved client-side
	Open        string // where URL opens: "tab", "panel" over the dashboard, "self" this tab
}

func (s ServiceView) Label() string {
	if s.Description != "" {
		return s.Description
	}
	return s.Name
}

// BluetoothView is the view model for the bluetooth section
type BluetoothView struct {
	Powered        bool
	PairingActive  bool
	PairingUntilMs int64 // pairing deadline as epoch millis, for the client-side countdown
	Scanning       bool
	ConnectedCount int
	Devices        []BluetoothDevice
}
