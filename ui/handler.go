package ui

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/b0bbywan/go-odio-api/backend"
	"github.com/b0bbywan/go-odio-api/events"
	"github.com/b0bbywan/go-odio-api/logger"
)

//go:embed templates
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

func LoadTemplates() *template.Template {
	var tmpl *template.Template
	funcMap := template.FuncMap{
		"icon": func(name string) (template.HTML, error) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "icon-"+name, nil); err != nil {
				return "", err
			}
			return template.HTML(buf.String()), nil
		},
		"mul": func(a, b float64) float64 {
			return a * b
		},
		"fmtMicros": func(us int64) string {
			total := int(us / 1_000_000)
			return fmt.Sprintf("%d:%02d", total/60, total%60)
		},
		"dict": func(values ...any) (map[string]any, error) {
			if len(values)%2 != 0 {
				return nil, fmt.Errorf("dict requires an even number of arguments")
			}
			d := make(map[string]any, len(values)/2)
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict keys must be strings")
				}
				d[key] = values[i+1]
			}
			return d, nil
		},
	}
	// Load all .gohtml templates recursively
	tmpl = template.Must(template.New("").Funcs(funcMap).ParseFS(templatesFS,
		"templates/base.gohtml",
		"templates/pages/*.gohtml",
		"templates/sections/*.gohtml",
		"templates/components/*.gohtml",
	))
	return tmpl
}

// Handler manages UI routes and rendering
type Handler struct {
	tmpl        *template.Template
	client      *APIClient
	broadcaster *backend.Broadcaster
	admin       string
	adminSocket string
}

// NewHandler creates a new UI handler with API client and event broadcaster
func NewHandler(apiPort int, broadcaster *backend.Broadcaster, admin, adminSocket string) *Handler {
	return &Handler{
		tmpl:        LoadTemplates(),
		client:      NewAPIClient(apiPort),
		broadcaster: broadcaster,
		admin:       admin,
		adminSocket: adminSocket,
	}
}

// Dashboard renders the main dashboard page
func (h *Handler) Dashboard(w http.ResponseWriter, r *http.Request) {
	logger.Debug("[ui] %s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)

	// Fetch server info to know which backends are available
	logger.Debug("[ui] → API GET /server")
	serverInfo, err := h.client.GetServerInfo()
	if err != nil {
		logger.Error("[ui] Failed to fetch server info: %v", err)
		http.Error(w, "Failed to load server information", http.StatusInternalServerError)
		return
	}
	logger.Debug("[ui] ← API /server: %d backends enabled",
		boolToInt(serverInfo.Backends.MPRIS)+
			boolToInt(serverInfo.Backends.PulseAudio)+
			boolToInt(serverInfo.Backends.Systemd))

	// Build view data, fetching each section whose backend is enabled
	b := serverInfo.Backends
	data := DashboardView{
		Title:      "Odio",
		ServerInfo: serverInfo,
		Players: fetchSection(b.MPRIS, "/players", h.client.GetPlayers,
			func(v []PlayerView) string { return fmt.Sprintf("%d players", len(v)) }),
		AudioData: fetchSection(b.PulseAudio, "/audio", h.client.GetAudio,
			func(v *AudioData) string {
				return fmt.Sprintf("%d clients, %d outputs", len(v.Clients), len(v.Outputs))
			}),
		Bluetooth: fetchSection(b.Bluetooth, "/bluetooth", h.client.GetBluetoothStatus,
			func(v *BluetoothView) string {
				return fmt.Sprintf("powered=%v pairing=%v", v.Powered, v.PairingActive)
			}),
		Services: fetchSection(b.Systemd, "/services", h.client.GetServices,
			func(v []ServiceView) string { return fmt.Sprintf("%d services", len(v)) }),
		Upgrade: fetchSection(b.Upgrade, "/upgrade", h.client.GetUpgrade,
			func(v *UpgradeStatus) string { return fmt.Sprintf("available=%v", v.UpgradeAvailable) }),
		Input: fetchSection(b.Input, "/input", h.client.GetInput,
			func(v *InputStatus) string { return fmt.Sprintf("%d devices", len(v.Devices)) }),
		Power: fetchSection(b.Power, "/power", h.client.GetPower,
			func(v *PowerStatus) string { return fmt.Sprintf("reboot=%v power_off=%v", v.Reboot, v.PowerOff) }),
	}
	data.Admin, data.AdminProxied = h.adminLink()

	// Render template
	if err := h.tmpl.ExecuteTemplate(w, "dashboard", data); err != nil {
		logger.Error("[ui] Template execution failed: %v", err)
		http.Error(w, "Failed to render page", http.StatusInternalServerError)
	}
}

// fetchSection returns what get fetches when the section's backend is enabled. A
// failed fetch is logged and returns the zero value, so the page still renders
// without the section.
func fetchSection[T any](enabled bool, path string, get func() (T, error), summary func(T) string) T {
	var zero T
	if !enabled {
		return zero
	}
	logger.Debug("[ui] → API GET %s", path)
	v, err := get()
	if err != nil {
		logger.Warn("[ui] Failed to fetch %s: %v", path, err)
		return zero
	}
	logger.Debug("[ui] ← API %s: %s", path, summary(v))
	return v
}

// sseSection maps an event type to the SSE event name and the section data fetcher.
type sseSection struct {
	name    string
	fetchFn func(h *Handler) (string, any, error)
	enabled func(b Backends) bool // nil: never in the connect snapshot
}

func fetchMPRIS(h *Handler) (string, any, error) {
	players, err := h.client.GetPlayers()
	return "section-mpris", players, err
}

func fetchAudio(h *Handler) (string, any, error) {
	data, err := h.client.GetAudio()
	return "section-pulseaudio", data, err
}

func fetchSystemd(h *Handler) (string, any, error) {
	services, err := h.client.GetServices()
	return "section-systemd", services, err
}

func fetchBluetooth(h *Handler) (string, any, error) {
	status, err := h.client.GetBluetoothStatus()
	return "section-bluetooth", status, err
}

func fetchUpgrade(h *Handler) (string, any, error) {
	status, err := h.client.GetUpgrade()
	return "section-upgrade", status, err
}

func fetchInput(h *Handler) (string, any, error) {
	status, err := h.client.GetInput()
	return "section-input", status, err
}

func fetchPower(h *Handler) (string, any, error) {
	status, err := h.client.GetPower()
	return "section-power", status, err
}

func fetchUpgradeRing(h *Handler) (string, any, error) {
	status, err := h.client.GetUpgrade()
	var run *UpgradeRun
	if status != nil {
		run = status.Run
	}
	return "upgrade-ring", run, err
}

var (
	mprisSection = &sseSection{name: "section-mpris", fetchFn: fetchMPRIS,
		enabled: func(b Backends) bool { return b.MPRIS }}
	audioSection = &sseSection{name: "section-audio", fetchFn: fetchAudio,
		enabled: func(b Backends) bool { return b.PulseAudio }}
	systemdSection = &sseSection{name: "section-systemd", fetchFn: fetchSystemd,
		enabled: func(b Backends) bool { return b.Systemd }}
	bluetoothSection = &sseSection{name: "section-bluetooth", fetchFn: fetchBluetooth,
		enabled: func(b Backends) bool { return b.Bluetooth }}
	upgradeSection = &sseSection{name: "section-upgrade", fetchFn: fetchUpgrade,
		enabled: func(b Backends) bool { return b.Upgrade }}
	upgradeRingSection = &sseSection{name: "upgrade-progress", fetchFn: fetchUpgradeRing}
	inputSection       = &sseSection{name: "section-input", fetchFn: fetchInput,
		enabled: func(b Backends) bool { return b.Input }}
	powerSection = &sseSection{name: "section-power", fetchFn: fetchPower,
		enabled: func(b Backends) bool { return b.Power }}

	// Send order: a section before what it contains (upgrade-progress is in section-upgrade).
	sseSections = []*sseSection{
		bluetoothSection, audioSection, mprisSection, systemdSection,
		upgradeSection, upgradeRingSection, inputSection, powerSection,
	}

	eventToSection = map[string]*sseSection{
		events.TypePlayerUpdated:   mprisSection,
		events.TypePlayerAdded:     mprisSection,
		events.TypePlayerRemoved:   mprisSection,
		events.TypePlayerTracklist: mprisSection,
		// player.position is intentionally NOT mapped here: re-rendering the
		// whole section every heartbeat tick (5s) made the card flicker. The
		// seeker is interpolated client-side from data-position +
		// data-position-updated-at, so the cache update alone (no UI fetch)
		// is enough to keep things accurate.

		events.TypeAudioUpdated:       audioSection,
		events.TypeAudioRemoved:       audioSection,
		events.TypeAudioOutputUpdated: audioSection,
		events.TypeAudioOutputRemoved: audioSection,
		events.TypeAudioProcessing:    audioSection,

		events.TypeServiceUpdated:   systemdSection,
		events.TypeBluetoothUpdated: bluetoothSection,
		events.TypeUpgradeInfo:      upgradeSection,
		events.TypeUpgradeProgress:  upgradeRingSection,
		// input.key is not mapped: a key press does not change the device list.
		events.TypeInputUpdated: inputSection,
		events.TypePowerUpdated: powerSection,
	}
)

const maxSectionAttempts = 3

// SSEEvents streams HTML section fragments as SSE events, opening with a snapshot
// of the page's sections so what was emitted while disconnected is not lost.
func (h *Handler) SSEEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	// Send headers now so EventSource opens without waiting for an event.
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Subscribe before the snapshot so no event is lost in between.
	ch := h.broadcaster.Subscribe()
	defer h.broadcaster.Unsubscribe(ch)

	// Debounce: collect dirty sections (value: failed attempts), flush on tick.
	const debounceInterval = 200 * time.Millisecond
	ticker := time.NewTicker(debounceInterval)
	defer ticker.Stop()

	dirty := h.snapshotSections()

	for {
		select {
		case <-r.Context().Done():
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			if e.Internal {
				continue // bus-only event (e.g. internal unit), not for the UI
			}
			if sec, found := eventToSection[e.Type]; found {
				dirty[sec] = 0
			}
		case <-ticker.C:
			for _, sec := range sseSections {
				attempts, pending := dirty[sec]
				if !pending {
					continue
				}
				sent, err := h.sendSection(w, flusher, sec, attempts == 0)
				if err != nil {
					return
				}
				if sent {
					delete(dirty, sec)
					continue
				}
				if attempts+1 >= maxSectionAttempts {
					logger.Warn("[ui/sse] giving up on %s after %d attempts", sec.name, attempts+1)
					delete(dirty, sec)
					continue
				}
				dirty[sec] = attempts + 1
			}
		}
	}
}

func (h *Handler) snapshotSections() map[*sseSection]int {
	dirty := make(map[*sseSection]int)
	info, err := h.client.GetServerInfo()
	if err != nil {
		logger.Warn("[ui/sse] no snapshot, failed to fetch server info: %v", err)
		return dirty
	}
	for _, sec := range sseSections {
		if sec.enabled != nil && sec.enabled(info.Backends) {
			dirty[sec] = 0
		}
	}
	return dirty
}

// sent is false when fetch or render failed (retry later); err means the stream is gone.
func (h *Handler) sendSection(w http.ResponseWriter, flusher http.Flusher, sec *sseSection, logFailure bool) (sent bool, err error) {
	tmplName, data, err := sec.fetchFn(h)
	if err != nil {
		if logFailure {
			logger.Warn("[ui/sse] failed to fetch data for %s: %v", sec.name, err)
		}
		return false, nil
	}

	var buf bytes.Buffer
	if err := h.tmpl.ExecuteTemplate(&buf, tmplName, data); err != nil {
		if logFailure {
			logger.Warn("[ui/sse] failed to render %s: %v", tmplName, err)
		}
		return false, nil
	}

	// SSE data lines cannot contain bare newlines — send each line as a separate data: field
	if _, err := fmt.Fprintf(w, "event: %s\n", sec.name); err != nil {
		return false, err
	}
	for _, line := range strings.Split(buf.String(), "\n") {
		if _, err := fmt.Fprintf(w, "data: %s\n", line); err != nil {
			return false, err
		}
	}
	if _, err := fmt.Fprint(w, "\n"); err != nil {
		return false, err
	}
	flusher.Flush()
	return true, nil
}

// boolToInt converts bool to int for counting
func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
