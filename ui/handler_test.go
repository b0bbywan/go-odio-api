package ui

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLoadTemplates verifies that all templates load without panic
// This is the most critical test - if templates don't load, the app will panic on startup
func TestLoadTemplates(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("LoadTemplates panicked: %v", r)
		}
	}()

	tmpl := LoadTemplates()
	if tmpl == nil {
		t.Fatal("LoadTemplates returned nil")
	}

	// Verify all required templates are defined
	requiredTemplates := []string{
		"base",
		"dashboard",
		"content",
		"section-mpris",
		"section-pulseaudio",
		"section-systemd",
		"section-bluetooth",
		"section-upgrade",
		"upgrade-ring",
		"section-input",
		"mpris-player",
		"pulseaudio-sink",
		"systemd-unit",
	}

	for _, name := range requiredTemplates {
		if tmpl.Lookup(name) == nil {
			t.Errorf("Required template '%s' not found", name)
		}
	}
}

// TestSectionTemplates verifies all section templates can be executed without panic
func TestSectionTemplates(t *testing.T) {
	tmpl := LoadTemplates()

	tests := []struct {
		name     string
		template string
		data     interface{}
	}{
		{
			name:     "MPRIS section with empty players",
			template: "section-mpris",
			data:     []PlayerView{},
		},
		{
			name:     "MPRIS section with player",
			template: "section-mpris",
			data: []PlayerView{
				{Name: "test", Artist: "Artist", Title: "Title", State: "Playing"},
			},
		},
		{
			name:     "PulseAudio section",
			template: "section-pulseaudio",
			data: &AudioView{
				Kind: "pipewire",
				DefaultSink: &AudioOutput{
					Name:        "test-sink",
					Description: "Test Sink",
					Volume:      0.5,
					Muted:       false,
					Default:     true,
				},
				Clients: []AudioClient{},
			},
		},
		{
			name:     "Systemd section with empty services",
			template: "section-systemd",
			data:     []ServiceView{},
		},
		{
			name:     "Systemd section with service",
			template: "section-systemd",
			data: []ServiceView{
				{Name: "test.service", Active: true, State: "running"},
			},
		},
		{
			name:     "Bluetooth section powered off",
			template: "section-bluetooth",
			data:     &BluetoothView{Powered: false},
		},
		{
			name:     "Bluetooth section powered on",
			template: "section-bluetooth",
			data:     &BluetoothView{Powered: true, ConnectedCount: 2},
		},
		{
			name:     "Bluetooth section pairing active",
			template: "section-bluetooth",
			data:     &BluetoothView{Powered: true, PairingActive: true, PairingUntilMs: 1_700_000_000_000},
		},
		{
			name:     "Upgrade badge up to date",
			template: "section-upgrade",
			data:     &UpgradeStatus{Current: "1.0", Latest: "1.0", UpgradeAvailable: false},
		},
		{
			name:     "Upgrade badge update available",
			template: "section-upgrade",
			data:     &UpgradeStatus{Current: "1.0", Latest: "1.1", UpgradeAvailable: true},
		},
		{
			name:     "Upgrade badge unknown (no detection)",
			template: "section-upgrade",
			data:     (*UpgradeStatus)(nil),
		},
		{
			name:     "Input badge with a remote",
			template: "section-input",
			data:     &InputStatus{Devices: []InputDevice{{Name: "gpio_ir_recv", Kind: "ir", State: "active"}}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Template %s panicked: %v", tt.template, r)
				}
			}()

			var buf bytes.Buffer
			err := tmpl.ExecuteTemplate(&buf, tt.template, tt.data)
			if err != nil {
				t.Fatalf("Failed to execute %s: %v", tt.template, err)
			}
			if buf.Len() == 0 {
				t.Errorf("%s produced empty output", tt.template)
			}
		})
	}
}

// TestUpgradeBadgeTemplate asserts the badge label per state and that the
// last-check time is surfaced in the tooltip; every state is a re-check button.
func TestUpgradeBadgeTemplate(t *testing.T) {
	tmpl := LoadTemplates()
	checked := time.Date(2026, 6, 15, 20, 46, 34, 0, time.UTC)

	// Badge is icon-only; state is asserted via the tooltip and a distinguishing
	// SVG path fragment of the expected icon.
	tests := []struct {
		name        string
		status      *UpgradeStatus
		wantInTitle string
		wantIconSVG string // path fragment unique to the expected icon
		wantPost    string // hx-post target for the click
		wantConfirm bool   // destructive action must be confirmed
	}{
		{
			name:        "up to date surfaces checked-at in tooltip, check icon, re-checks",
			status:      &UpgradeStatus{Current: "1.0", Latest: "1.0", UpgradeAvailable: false, CheckedAt: checked, CanCheck: true},
			wantInTitle: "Up to date · checked " + (&UpgradeStatus{CheckedAt: checked}).CheckedAtLabel(),
			wantIconSVG: "M20 6 9 17l-5-5", // icon-check
			wantPost:    "/upgrade/check",
		},
		{
			name:        "update available surfaces latest version, arrow-up icon, installs with confirm",
			status:      &UpgradeStatus{Current: "1.0", Latest: "1.1", UpgradeAvailable: true, CheckedAt: checked, CanUpgrade: true},
			wantInTitle: "Upgrade available: 1.1",
			wantIconSVG: "M12 19V5", // icon-arrow-up
			wantPost:    "/upgrade/start",
			wantConfirm: true,
		},
		{
			name:        "unknown shows check prompt, refresh icon, re-checks",
			status:      &UpgradeStatus{CanCheck: true},
			wantInTitle: "Check for upgrades",
			wantIconSVG: "M21 3v5h-5", // icon-rotate-cw
			wantPost:    "/upgrade/check",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "section-upgrade", tt.status); err != nil {
				t.Fatalf("execute section-upgrade: %v", err)
			}
			out := buf.String()
			if !strings.Contains(out, tt.wantInTitle) {
				t.Errorf("expected tooltip %q in output, got: %s", tt.wantInTitle, out)
			}
			if !strings.Contains(out, tt.wantIconSVG) {
				t.Errorf("expected icon path %q in output, got: %s", tt.wantIconSVG, out)
			}
			if !strings.Contains(out, `hx-post="`+tt.wantPost+`"`) {
				t.Errorf("expected hx-post %q in output, got: %s", tt.wantPost, out)
			}
			if gotConfirm := strings.Contains(out, "hx-confirm="); gotConfirm != tt.wantConfirm {
				t.Errorf("hx-confirm present = %v, want %v; output: %s", gotConfirm, tt.wantConfirm, out)
			}
		})
	}
}

// TestInputBadgeTemplate asserts the badge draws one icon per remote, named in
// its tooltip, red when denied and dimmed while opening, and nothing at all
// without a remote.
func TestInputBadgeTemplate(t *testing.T) {
	tmpl := LoadTemplates()

	tests := []struct {
		name      string
		status    *InputStatus
		wantIcons []string // one opening tag per icon, in order
	}{
		{name: "no status", status: nil},
		{name: "no device", status: &InputStatus{}},
		{
			name: "one icon per active device",
			status: &InputStatus{Devices: []InputDevice{
				{Name: "vc4-hdmi", Kind: "cec", State: "active"},
				{Name: "gpio_ir_recv", Kind: "ir", State: "active"},
			}},
			wantIcons: []string{
				`<span title="vc4-hdmi (cec)">`,
				`<span title="gpio_ir_recv (ir)">`,
			},
		},
		{
			name: "an opening device is dimmed",
			status: &InputStatus{Devices: []InputDevice{
				{Name: "gpio_ir_recv", Kind: "ir", State: "opening"},
			}},
			wantIcons: []string{`<span class="opacity-50" title="gpio_ir_recv (ir) · opening">`},
		},
		{
			name: "a denied device is red, the others are not",
			status: &InputStatus{Devices: []InputDevice{
				{Name: "gpio_ir_recv", Kind: "ir", State: "active"},
				{Name: "Logitech K400", Kind: "forced", State: "denied"},
			}},
			wantIcons: []string{
				`<span title="gpio_ir_recv (ir)">`,
				`<span class="text-red-400" title="Logitech K400 (forced) · denied">`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "section-input", tt.status); err != nil {
				t.Fatalf("execute section-input: %v", err)
			}
			out := buf.String()
			if len(tt.wantIcons) == 0 && out != "" {
				t.Errorf("expected no output without a remote, got: %q", out)
			}
			if got := strings.Count(out, "<svg"); got != len(tt.wantIcons) {
				t.Errorf("%d icons drawn, want %d, got: %s", got, len(tt.wantIcons), out)
			}
			rest := out
			for _, want := range tt.wantIcons {
				i := strings.Index(rest, want)
				if i < 0 {
					t.Fatalf("expected %q, in order, in output: %s", want, out)
				}
				rest = rest[i+len(want):]
			}
		})
	}
}

// TestPowerButtonsTemplate asserts a pending reboot swaps the reboot icon for
// a "!" that reveals the reboot icon on hover, with the packages in the tooltip.
func TestPowerButtonsTemplate(t *testing.T) {
	const (
		rebootIcon = "M21 12a9 9"
		bangIcon   = "M12 4v10"
	)
	tmpl := LoadTemplates()

	tests := []struct {
		name       string
		status     *PowerStatus
		want       []string
		wantNoBang bool
	}{
		{name: "no status", status: nil, wantNoBang: true},
		{
			name:       "reboot not required",
			status:     &PowerStatus{Reboot: true, PowerOff: true},
			want:       []string{`hx-post="/power/power_off"`, `title="Reboot"`, rebootIcon},
			wantNoBang: true,
		},
		{
			name:   "reboot required with packages",
			status: &PowerStatus{Reboot: true, RebootRequired: true, RebootRequiredBy: []string{"linux-image-6.12.57+deb13-amd64", "dbus"}},
			want: []string{
				`text-lime`,
				`title="Reboot required (linux-image-6.12.57&#43;deb13-amd64, dbus)"`,
				`<span class="group-hover:hidden">`, bangIcon,
				`<span class="hidden group-hover:inline-flex">`, rebootIcon,
			},
		},
		{
			name:   "reboot required without packages",
			status: &PowerStatus{Reboot: true, RebootRequired: true},
			want:   []string{`title="Reboot required"`, bangIcon, rebootIcon},
		},
		{
			name:       "reboot required but reboot disabled",
			status:     &PowerStatus{PowerOff: true, RebootRequired: true},
			want:       []string{`hx-post="/power/power_off"`},
			wantNoBang: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "section-power", tt.status); err != nil {
				t.Fatalf("execute section-power: %v", err)
			}
			out := buf.String()
			if tt.status == nil && strings.TrimSpace(out) != "" {
				t.Errorf("expected no output without a status, got: %q", out)
			}
			rest := out
			for _, want := range tt.want {
				i := strings.Index(rest, want)
				if i < 0 {
					t.Fatalf("expected %q, in order, in output: %s", want, out)
				}
				rest = rest[i+len(want):]
			}
			if tt.wantNoBang && strings.Contains(out, bangIcon) {
				t.Errorf("unexpected \"!\" icon in output: %s", out)
			}
		})
	}
}

func TestUpgradeBadgeRunning(t *testing.T) {
	tmpl := LoadTemplates()
	pct := 42

	render := func(status *UpgradeStatus) string {
		t.Helper()
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "section-upgrade", status); err != nil {
			t.Fatalf("execute section-upgrade: %v", err)
		}
		return buf.String()
	}

	// Running badge is the ring's sse-swap target, no click action.
	out := render(&UpgradeStatus{Latest: "1.1", Run: &UpgradeRun{State: "running", Percent: &pct}})
	if !strings.Contains(out, `sse-swap="upgrade-progress"`) {
		t.Errorf("running badge should be the ring sse-swap target, got: %s", out)
	}
	if strings.Contains(out, "hx-post=") {
		t.Errorf("running badge should not be clickable, got: %s", out)
	}

	// Ring fill: stroke-dashoffset = 100 - percent.
	if !strings.Contains(out, `stroke-dashoffset="58"`) {
		t.Errorf("ring should reflect 42%% (offset 58), got: %s", out)
	}

	// No percent yet → spinner, no ring.
	noPct := render(&UpgradeStatus{Latest: "1.1", Run: &UpgradeRun{State: "running"}})
	if !strings.Contains(noPct, "spinner") || strings.Contains(noPct, "upgrade-ring-fill") {
		t.Errorf("running without percent should be a spinner, got: %s", noPct)
	}

	// The tooltip rides in the ring fragment upgrade-progress swaps in, so the step stays current.
	renderRing := func(run *UpgradeRun) string {
		t.Helper()
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "upgrade-ring", run); err != nil {
			t.Fatalf("execute upgrade-ring: %v", err)
		}
		return buf.String()
	}
	if ring := renderRing(&UpgradeRun{State: "running", Percent: &pct, Step: "finalize"}); !strings.Contains(ring, "<title>Upgrading… finalize</title>") {
		t.Errorf("ring should carry the step tooltip, got: %s", ring)
	}
	if spin := renderRing(&UpgradeRun{State: "running", Step: "setup"}); !strings.Contains(spin, `title="Upgrading… setup"`) {
		t.Errorf("spinner should carry the step tooltip, got: %s", spin)
	}
}

func TestUpgradeBadgeFailed(t *testing.T) {
	tmpl := LoadTemplates()

	render := func(status *UpgradeStatus) string {
		t.Helper()
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "section-upgrade", status); err != nil {
			t.Fatalf("execute section-upgrade: %v", err)
		}
		return buf.String()
	}

	// A failed verdict wins over UpgradeAvailable: the alert icon shows by
	// default and swaps to the green upgrade arrow on hover, with a retry button.
	out := render(&UpgradeStatus{
		Latest: "1.1", UpgradeAvailable: true, CanUpgrade: true,
		Run: &UpgradeRun{State: "failed"},
	})
	if !strings.Contains(out, "m21.73 18-8-14") {
		t.Errorf("failed badge should show the alert icon, got: %s", out)
	}
	if !strings.Contains(out, "group-hover:hidden") || !strings.Contains(out, "group-hover:inline-flex") {
		t.Errorf("failed badge should swap icons on hover, got: %s", out)
	}
	if !strings.Contains(out, "M12 19V5") {
		t.Errorf("failed badge should reveal the upgrade arrow on hover, got: %s", out)
	}
	if !strings.Contains(out, `hx-post="/upgrade/start"`) || !strings.Contains(out, "hx-confirm=") {
		t.Errorf("failed badge with trigger should retry the upgrade, got: %s", out)
	}

	// Without the trigger it is a static indicator, no click action.
	gated := render(&UpgradeStatus{Latest: "1.1", Run: &UpgradeRun{State: "failed"}})
	if strings.Contains(gated, "hx-post=") {
		t.Errorf("failed badge without trigger must not be clickable, got: %s", gated)
	}
	if !strings.Contains(gated, "m21.73 18-8-14") {
		t.Errorf("failed badge without trigger should still show the alert icon, got: %s", gated)
	}

	// A succeeded run is idle, not a failure: no alert icon.
	ok := render(&UpgradeStatus{Latest: "1.0", Run: &UpgradeRun{State: "idle"}})
	if strings.Contains(ok, "m21.73 18-8-14") {
		t.Errorf("succeeded (idle) run must not show the alert icon, got: %s", ok)
	}
}

// TestUpgradeBadgeGatedActions verifies the badge renders a static icon (no
// hx-post) when the matching trigger is unavailable, e.g. result-file-only mode.
func TestUpgradeBadgeGatedActions(t *testing.T) {
	tmpl := LoadTemplates()

	render := func(status *UpgradeStatus) string {
		t.Helper()
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "section-upgrade", status); err != nil {
			t.Fatalf("execute section-upgrade: %v", err)
		}
		return buf.String()
	}

	cases := []struct {
		name    string
		status  *UpgradeStatus
		wantSVG string
	}{
		{"available without upgrade trigger", &UpgradeStatus{Latest: "1.1", UpgradeAvailable: true}, "M12 19V5"},
		{"up to date without check trigger", &UpgradeStatus{Latest: "1.0", UpgradeAvailable: false}, "M20 6 9 17l-5-5"},
		{"unknown without check trigger", &UpgradeStatus{}, "M21 3v5h-5"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			out := render(tt.status)
			if strings.Contains(out, "hx-post=") {
				t.Errorf("no trigger available, badge must not be clickable, got: %s", out)
			}
			if !strings.Contains(out, tt.wantSVG) {
				t.Errorf("expected icon path %q (still shown as indicator), got: %s", tt.wantSVG, out)
			}
		})
	}
}

// TestComponentTemplates verifies all component templates can be executed without panic
func TestComponentTemplates(t *testing.T) {
	tmpl := LoadTemplates()

	tests := []struct {
		name     string
		template string
		data     interface{}
	}{
		{
			name:     "MPRIS player",
			template: "mpris-player",
			data: PlayerView{
				Name:   "test-player",
				Artist: "Test Artist",
				Title:  "Test Title",
				State:  "Playing",
			},
		},
		{
			name:     "PulseAudio sink",
			template: "pulseaudio-sink",
			data: AudioClient{
				Name:        "test-sink",
				Application: "Test App",
				Volume:      0.75,
				Muted:       false,
			},
		},
		{
			name:     "PulseAudio sink muted",
			template: "pulseaudio-sink",
			data: AudioClient{
				Name:   "test-sink",
				Volume: 0.5,
				Muted:  true,
			},
		},
		{
			name:     "Systemd unit active",
			template: "systemd-unit",
			data: ServiceView{
				Name:        "test.service",
				Description: "Test Service",
				Active:      true,
				State:       "running",
			},
		},
		{
			name:     "Systemd unit inactive",
			template: "systemd-unit",
			data: ServiceView{
				Name:   "test.service",
				Active: false,
				State:  "stopped",
			},
		},
		{
			name:     "Systemd unit with URL",
			template: "systemd-unit",
			data: ServiceView{
				Name:        "mympd.service",
				Description: "myMPD",
				Active:      true,
				State:       "running",
				IsUser:      true,
				URL:         ":8080",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Template %s panicked: %v", tt.template, r)
				}
			}()

			var buf bytes.Buffer
			err := tmpl.ExecuteTemplate(&buf, tt.template, tt.data)
			if err != nil {
				t.Fatalf("Failed to execute %s: %v", tt.template, err)
			}
			if buf.Len() == 0 {
				t.Errorf("%s produced empty output", tt.template)
			}
		})
	}
}

// TestConvertPlayers verifies player conversion logic
func TestConvertPlayers(t *testing.T) {
	tests := []struct {
		name     string
		input    []Player
		expected []PlayerView
	}{
		{
			name:     "empty players",
			input:    []Player{},
			expected: []PlayerView{},
		},
		{
			name: "player with metadata",
			input: []Player{
				{
					Name:   "test-player",
					Status: "Playing",
					Metadata: map[string]string{
						"xesam:artist": "Test Artist",
						"xesam:title":  "Test Title",
						"xesam:album":  "Test Album",
					},
				},
			},
			expected: []PlayerView{
				{
					Name:   "test-player",
					Artist: "Test Artist",
					Title:  "Test Title",
					Album:  "Test Album",
					State:  "Playing",
				},
			},
		},
		{
			name: "player without metadata",
			input: []Player{
				{
					Name:     "test-player",
					Status:   "Paused",
					Metadata: map[string]string{},
				},
			},
			expected: []PlayerView{
				{
					Name:  "test-player",
					State: "Paused",
				},
			},
		},
		{
			name: "player with file:// artUrl gets cover proxy URL",
			input: []Player{
				{
					Name:   "org.mpris.MediaPlayer2.mpd",
					Status: "Playing",
					Metadata: map[string]string{
						"mpris:artUrl":  "file:///tmp/cover.jpg",
						"mpris:trackid": "/org/mpd/track/1",
					},
				},
			},
			expected: []PlayerView{
				{
					Name:   "org.mpris.MediaPlayer2.mpd",
					ArtUrl: "/players/org.mpris.MediaPlayer2.mpd/cover?a=file%3A%2F%2F%2Ftmp%2Fcover.jpg&t=%2Forg%2Fmpd%2Ftrack%2F1",
					State:  "Playing",
				},
			},
		},
		{
			name: "player with https:// artUrl gets cover proxy URL",
			input: []Player{
				{
					Name:   "org.mpris.MediaPlayer2.spotify",
					Status: "Playing",
					Metadata: map[string]string{
						"mpris:artUrl":  "https://i.scdn.co/image/abc123",
						"mpris:trackid": "/com/spotify/track/abc123",
					},
				},
			},
			expected: []PlayerView{
				{
					Name:   "org.mpris.MediaPlayer2.spotify",
					ArtUrl: "/players/org.mpris.MediaPlayer2.spotify/cover?a=https%3A%2F%2Fi.scdn.co%2Fimage%2Fabc123&t=%2Fcom%2Fspotify%2Ftrack%2Fabc123",
					State:  "Playing",
				},
			},
		},
		{
			name: "player without artUrl has empty ArtUrl",
			input: []Player{
				{
					Name:     "org.mpris.MediaPlayer2.vlc",
					Status:   "Playing",
					Metadata: map[string]string{},
				},
			},
			expected: []PlayerView{
				{
					Name:  "org.mpris.MediaPlayer2.vlc",
					State: "Playing",
				},
			},
		},
		{
			name: "stopped player is filtered out",
			input: []Player{
				{
					Name:     "org.mpris.MediaPlayer2.vlc",
					Status:   "Stopped",
					Metadata: map[string]string{},
				},
			},
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertPlayers(tt.input)
			if tt.expected == nil {
				if len(result) != 0 {
					t.Fatalf("Expected no players, got %d", len(result))
				}
				return
			}
			if len(result) != len(tt.expected) {
				t.Fatalf("Expected %d players, got %d", len(tt.expected), len(result))
			}
			for i := range result {
				if result[i].Name != tt.expected[i].Name {
					t.Errorf("Player %d: expected name '%s', got '%s'", i, tt.expected[i].Name, result[i].Name)
				}
				if result[i].State != tt.expected[i].State {
					t.Errorf("Player %d: expected state '%s', got '%s'", i, tt.expected[i].State, result[i].State)
				}
				if result[i].ArtUrl != tt.expected[i].ArtUrl {
					t.Errorf("Player %d: expected ArtUrl '%s', got '%s'", i, tt.expected[i].ArtUrl, result[i].ArtUrl)
				}
			}
		})
	}
}

// TestPlayerDisplayName verifies the precedence Identity > cleaned bus_name
// and capitalization of the first letter.
func TestPlayerDisplayName(t *testing.T) {
	tests := []struct {
		name     string
		input    Player
		expected string
	}{
		{
			name:     "identity wins over bus_name and is returned as-is",
			input:    Player{Name: "org.mpris.MediaPlayer2.chromium.instance5961", Identity: "Chrome"},
			expected: "Chrome",
		},
		{
			name:     "identity is not re-capitalized",
			input:    Player{Identity: "audacious"},
			expected: "audacious",
		},
		{
			name:     "fallback strips instance suffix and capitalizes",
			input:    Player{Name: "org.mpris.MediaPlayer2.chromium.instance5961"},
			expected: "Chromium",
		},
		{
			name:     "fallback for plain bus_name",
			input:    Player{Name: "org.mpris.MediaPlayer2.spotify"},
			expected: "Spotify",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := playerDisplayName(tt.input); got != tt.expected {
				t.Errorf("playerDisplayName(%+v) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

// TestGetAudio_FilterCorked verifies that corked audio clients are excluded
// unless they are muted, which must stay visible to be unmuted.
func TestGetAudio_FilterCorked(t *testing.T) {
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/audio", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{
			"kind": "pipewire",
			"clients": [
				{"index": 1, "name": "Spotify", "app": "spotify", "volume": 1.0, "muted": false, "corked": false},
				{"index": 2, "name": "Firefox", "app": "firefox", "volume": 0.5, "muted": false, "corked": true},
				{"index": 3, "name": "Chrome", "app": "chrome", "volume": 0.5, "muted": true, "corked": true}
			],
			"outputs": []
		}`)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	server := httptest.NewServer(apiMux)
	defer server.Close()

	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewAPIClient(port)

	data, err := client.GetAudio()
	if err != nil {
		t.Fatalf("GetAudio failed: %v", err)
	}
	if len(data.Clients) != 2 {
		t.Fatalf("expected 2 clients, got %d", len(data.Clients))
	}
	if data.Clients[0].Name != "Spotify" || data.Clients[1].Name != "Chrome" {
		t.Errorf("expected Spotify and Chrome, got %s and %s", data.Clients[0].Name, data.Clients[1].Name)
	}
}

func TestGetAudio_Processing(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []ProcessingFeature
	}{
		{
			name: "managed",
			body: `{"kind": "pulseaudio", "clients": [], "outputs": [], "processing": [
				{"name": "mono", "state": "active"},
				{"name": "network_sink", "state": "error", "error": "no private LAN subnet to allow"}
			]}`,
			want: []ProcessingFeature{
				{Name: "mono", State: "active"},
				{Name: "network_sink", State: "error", Error: "no private LAN subnet to allow"},
			},
		},
		{
			name: "not managed",
			body: `{"kind": "pulseaudio", "clients": [], "outputs": []}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			apiMux := http.NewServeMux()
			apiMux.HandleFunc("/audio", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := w.Write([]byte(tt.body)); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
				}
			})
			server := httptest.NewServer(apiMux)
			defer server.Close()

			u, _ := url.Parse(server.URL)
			port, _ := strconv.Atoi(u.Port())

			data, err := NewAPIClient(port).GetAudio()
			if err != nil {
				t.Fatalf("GetAudio failed: %v", err)
			}
			if !reflect.DeepEqual(data.Processing, tt.want) {
				t.Errorf("Processing = %+v, want %+v", data.Processing, tt.want)
			}
		})
	}
}

func TestAudioProcessingTemplate(t *testing.T) {
	tmpl := LoadTemplates()
	sink := &AudioOutput{Name: "sink", Description: "Sink", Volume: 0.5, Default: true}

	t.Run("not managed", func(t *testing.T) {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "section-pulseaudio", &AudioView{DefaultSink: sink}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "audio-processing") {
			t.Error("processing block rendered without processing")
		}
	})

	var buf bytes.Buffer
	data := &AudioView{DefaultSink: sink, Processing: []ProcessingFeature{
		{Name: "mono", State: "disabled"},
		{Name: "network_sink", State: "error", Error: "no private LAN subnet to allow"},
		{Name: "zeroconf_discover", State: "active"},
		{Name: "future", State: "disabled"},
	}}
	if err := tmpl.ExecuteTemplate(&buf, "section-pulseaudio", data); err != nil {
		t.Fatal(err)
	}
	html := buf.String()
	for _, want := range []string{
		`id="audio-processing"`,
		`aria-checked="false" aria-label="Mono downmix"`,
		`hx-post="/audio/processing/mono/enable"`,
		`aria-checked="true" aria-label="Network audio sink"`,
		`hx-post="/audio/processing/network_sink/disable"`,
		`aria-checked="true" aria-label="Discover network sinks"`,
		`hx-post="/audio/processing/zeroconf_discover/disable"`,
		`aria-checked="false" aria-label="future"`,
		"no private LAN subnet to allow",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	block := html[strings.Index(html, `id="audio-processing"`):]
	summary := block[:strings.Index(block, "</summary>")]
	if strings.Contains(summary, `title="Mono downmix"`) {
		t.Error("disabled mono shown in the collapsed summary")
	}
	if !strings.Contains(summary, `title="Network audio sink"`) {
		t.Error("network sink in error missing from the collapsed summary")
	}
}

// TestGetAudio_MultiOutput verifies the group panel data: rows for every
// output, checked state from the membership, the group itself left out of its
// own list, and a checked output that is away kept as a grey row.
func TestGetAudio_MultiOutput(t *testing.T) {
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/audio", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{
			"kind": "pulseaudio",
			"clients": [],
			"outputs": [
				{"name": "odio_multi", "description": "Multi-output", "default": true, "volume": 1.0},
				{"name": "alsa_output.pci-0000_00_10.0.analog-stereo", "description": "Built-in Audio", "volume": 0.8},
				{"name": "hdmi_out", "description": "HDMI", "volume": 1.0}
			],
			"multi_output": {"sink": "odio_multi", "outputs": [
				{"sink": "alsa_output.pci-0000_00_10.0.analog-stereo", "delay_ms": 150},
				{"sink": "bluez_sink.AA_BB_CC_DD_EE_FF.a2dp_sink", "delay_ms": 40, "description": "Portable Speaker"}
			]}
		}`)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	server := httptest.NewServer(apiMux)
	defer server.Close()

	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	data, err := NewAPIClient(port).GetAudio()
	if err != nil {
		t.Fatalf("GetAudio failed: %v", err)
	}

	// the group is labelled for people wherever it is shown
	if data.DefaultSink.Description != multiOutputLabel {
		t.Errorf("group description = %q, want %q", data.DefaultSink.Description, multiOutputLabel)
	}

	v := data.MultiOutput
	if v == nil {
		t.Fatal("MultiOutput view is nil")
	}
	if v.Sink != "odio_multi" || v.Count != 2 {
		t.Errorf("view = %+v, want the group sink with 2 checked outputs", v)
	}
	if len(v.Rows) != 3 {
		t.Fatalf("rows = %d (%+v), want every output", len(v.Rows), v.Rows)
	}
	want := []MultiOutputRow{
		{Sink: "alsa_output.pci-0000_00_10.0.analog-stereo", Label: "Built-in Audio",
			DelayMs: 150, Checked: true, Available: true, Volume: 0.8},
		{Sink: "hdmi_out", Label: "HDMI", Available: true, Volume: 1.0},
		{Sink: "bluez_sink.AA_BB_CC_DD_EE_FF.a2dp_sink", Label: "Portable Speaker",
			DelayMs: 40, Checked: true, Available: false},
	}
	if !reflect.DeepEqual(v.Rows, want) {
		t.Errorf("rows =\n  %+v\nwant\n  %+v", v.Rows, want)
	}
}

// TestMultiOutputTemplate renders the group's spoiler: a row per output with
// its check, volume and delay, the away output grey but still checked.
func TestMultiOutputTemplate(t *testing.T) {
	tmpl := LoadTemplates()
	view := &AudioView{
		DefaultSink: &AudioOutput{Name: "odio_multi", Description: multiOutputLabel, Default: true},
		MultiOutput: &MultiOutputView{
			Sink:  "odio_multi",
			Count: 2,
			Rows: []MultiOutputRow{
				{Sink: "alsa_output.pci-0000_00_10.0.analog-stereo", Label: "Built-in Audio",
					DelayMs: 150, Checked: true, Available: true, Volume: 0.8},
				{Sink: "hdmi_out", Label: "HDMI", Available: true},
				{Sink: "bluez_sink.AA_BB_CC_DD_EE_FF.a2dp_sink", Label: "Portable Speaker",
					DelayMs: 40, Checked: true, Available: false},
			},
		},
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "section-pulseaudio", view); err != nil {
		t.Fatalf("ExecuteTemplate: %v", err)
	}
	out := buf.String()

	for _, want := range []string{
		`<details id="multi-output-members"`,
		"Multi Output (2)",
		// checked rows offer an uncheck, unchecked ones an check carrying the delay
		`hx-post="/audio/multi_output/alsa_output.pci-0000_00_10.0.analog-stereo/disable"`,
		`hx-post="/audio/multi_output/hdmi_out/enable"`,
		// the enable reads the delay out of the row, whose lines hold it below
		`delay_ms: parseInt(this.closest("li").querySelector("input[type=number]").value) || 0`,
		// delay: editable while checked, by typing or by the 5 ms steppers
		`hx-post="/audio/multi_output/alsa_output.pci-0000_00_10.0.analog-stereo/delay"`,
		`value="150"`,
		`>−</button>`,
		`>+</button>`,
		`delay_ms: Math.max(0, Math.min(1000, (parseInt(this.parentElement.querySelector("input").value) || 0) + 5))`,
		`[appearance:textfield]`,
		// volume of an output rides the output endpoint
		`hx-post="/audio/outputs/alsa_output.pci-0000_00_10.0.analog-stereo/volume"`,
		// the away output: grey, still checked, no volume slider, no delay post
		"Portable Speaker",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "opacity-60"); n != 1 {
		t.Errorf("%d dimmed rows, want only the away output; out:\n%s", n, out)
	}
	// Every post that can carry a body must declare json-enc: the server
	// answers 415 to anything but application/json.
	const marker = `hx-post="/audio/multi_output/`
	posts := 0
	for from := 0; ; {
		i := strings.Index(out[from:], marker)
		if i < 0 {
			break
		}
		at := from + i
		from = at + len(marker)
		posts++
		tagStart := strings.LastIndex(out[:at], ">") + 1
		if !strings.Contains(out[tagStart:at], `hx-ext="json-enc"`) {
			t.Errorf("multi_output post without json-enc: %s", out[tagStart:strings.Index(out[at:], " ")+at])
		}
	}
	if posts == 0 {
		t.Error("no multi_output posts rendered")
	}
	// an unchecked output only carries its delay into the check: no steppers,
	// no delay posts
	unchecked := out[strings.Index(out, `title="hdmi_out"`):]
	unchecked = unchecked[:strings.Index(unchecked, "</li>")]
	for _, bad := range []string{"/delay", ">−</button>", ">+</button>"} {
		if strings.Contains(unchecked, bad) {
			t.Errorf("unchecked row must not contain %q:\n%s", bad, unchecked)
		}
	}
	away := out[strings.Index(out, "Portable Speaker"):]
	if strings.Contains(away[:strings.Index(away, "</li>")], "/volume") {
		t.Error("away output must not offer a volume slider")
	}
}

// The panel follows the choice: with another output as the default sink the
// spoiler is not rendered at all — it would be noise over every other output.
func TestMultiOutputTemplate_HiddenWhenNotDefault(t *testing.T) {
	tmpl := LoadTemplates()
	view := &AudioView{
		DefaultSink: &AudioOutput{Name: "alsa_output.pci-0000_00_10.0.analog-stereo", Description: "Built-in Audio", Default: true},
		MultiOutput: &MultiOutputView{
			Sink:  "odio_multi",
			Count: 1,
			Rows: []MultiOutputRow{
				{Sink: "alsa_output.pci-0000_00_10.0.analog-stereo", Label: "Built-in Audio", DelayMs: 150, Checked: true, Available: true},
			},
		},
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "section-pulseaudio", view); err != nil {
		t.Fatalf("ExecuteTemplate: %v", err)
	}

	if strings.Contains(buf.String(), "multi-output-members") {
		t.Error("multi output spoiler rendered while another sink is the default")
	}
}

// TestConvertBluetooth verifies bluetooth conversion logic
func TestConvertBluetooth(t *testing.T) {
	t.Run("nil status returns nil", func(t *testing.T) {
		if got := convertBluetooth(nil); got != nil {
			t.Errorf("expected nil, got %+v", got)
		}
	})

	t.Run("powered off no devices", func(t *testing.T) {
		got := convertBluetooth(&BluetoothStatus{Powered: false})
		if got.Powered {
			t.Error("expected Powered=false")
		}
		if got.ConnectedCount != 0 {
			t.Errorf("expected ConnectedCount=0, got %d", got.ConnectedCount)
		}
	})

	t.Run("counts only connected devices", func(t *testing.T) {
		got := convertBluetooth(&BluetoothStatus{
			Powered: true,
			KnownDevices: []BluetoothDevice{
				{Address: "AA:BB:CC:DD:EE:01", Connected: true},
				{Address: "AA:BB:CC:DD:EE:02", Connected: false},
				{Address: "AA:BB:CC:DD:EE:03", Connected: true},
			},
		})
		if got.ConnectedCount != 2 {
			t.Errorf("expected ConnectedCount=2, got %d", got.ConnectedCount)
		}
	})

	t.Run("pairing active exposes the deadline", func(t *testing.T) {
		until := time.Now().Add(45 * time.Second)
		got := convertBluetooth(&BluetoothStatus{
			PairingActive: true,
			PairingUntil:  &until,
		})
		if !got.PairingActive {
			t.Error("expected PairingActive=true")
		}
		// The raw deadline is passed through; clamping/decrement is client-side.
		if got.PairingUntilMs != until.UnixMilli() {
			t.Errorf("expected PairingUntilMs=%d, got %d", until.UnixMilli(), got.PairingUntilMs)
		}
	})

	t.Run("no pairing leaves the deadline zero", func(t *testing.T) {
		got := convertBluetooth(&BluetoothStatus{PairingActive: false})
		if got.PairingUntilMs != 0 {
			t.Errorf("expected PairingUntilMs=0, got %d", got.PairingUntilMs)
		}
	})

	t.Run("sorts connected first, then discovered, then known by label", func(t *testing.T) {
		got := convertBluetooth(&BluetoothStatus{
			Powered: true,
			KnownDevices: []BluetoothDevice{
				{Address: "AA:BB:CC:DD:EE:02", Name: "Bose", Bonded: true},                 // known, idle
				{Address: "AA:BB:CC:DD:EE:01", Name: "JBL", Bonded: true, Connected: true}, // connected
				{Address: "AA:BB:CC:DD:EE:03", Name: "Newbie"},                             // freshly discovered
			},
		})
		want := []string{"JBL", "Newbie", "Bose"}
		for i, w := range want {
			if got.Devices[i].Name != w {
				t.Errorf("device order = [%s %s %s], want %v",
					got.Devices[0].Name, got.Devices[1].Name, got.Devices[2].Name, want)
				break
			}
		}
	})
}

// TestBluetoothDevicesTemplate renders the device dropdown and asserts the
// connect/disconnect buttons carry the device address in hx-vals (html/template
// must not mangle the embedded JSON), and that a nameless device falls back to
// its address.
func TestBluetoothDevicesTemplate(t *testing.T) {
	tmpl := LoadTemplates()
	view := &BluetoothView{
		Powered: true,
		Devices: []BluetoothDevice{
			{Address: "40:C1:F6:D4:67:88", Name: "JBL Go 3", Connected: true},
			{Address: "2C:41:A1:BD:D1:45", Name: "Bose Solo 5", Trusted: true},
			{Address: "A8:71:16:71:A0:9B"}, // discovered, no name
		},
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "section-bluetooth", view); err != nil {
		t.Fatalf("ExecuteTemplate: %v", err)
	}
	out := buf.String()

	wants := []string{
		"JBL Go 3",
		"Bose Solo 5",
		"A8:71:16:71:A0:9B",                // nameless device falls back to its address
		`hx-post="/bluetooth/disconnect"`,  // connected device → disconnect
		`hx-post="/bluetooth/connect"`,     // others → connect
		`{"address": "40:C1:F6:D4:67:88"}`, // hx-vals JSON survives html/template
	}
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("expected %q in rendered section, got:\n%s", w, out)
		}
	}
}

// TestSystemdUnitTemplate_URLLink asserts that when a service has a URL, the
// description is rendered as a clickable <a> wired to openServiceUrl, and
// without one the description stays plain text.
func TestSystemdUnitTemplate_URLLink(t *testing.T) {
	tmpl := LoadTemplates()

	tests := []struct {
		name    string
		view    ServiceView
		wantSub string
		denySub string
	}{
		{
			name:    "with URL renders link",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", Active: true, URL: ":8080"},
			wantSub: `onclick="openServiceUrl(':8080'); return false;"`,
		},
		{
			name:    "with URL has tooltip",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", Active: true, URL: ":8080"},
			wantSub: `title=":8080"`,
		},
		{
			name:    "with URL appends external-link arrow",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", Active: true, URL: ":8080"},
			wantSub: "↗",
		},
		{
			name:    "without URL renders no anchor",
			view:    ServiceView{Name: "mpd.service", Description: "MPD", Active: true},
			denySub: "openServiceUrl",
		},
		{
			name:    "panel opens the panel",
			view:    ServiceView{Name: "snapclient.service", Description: "Snapcast client", URL: ":1780", Open: "panel"},
			wantSub: `onclick="openServicePanel(':1780', 'Snapcast client'); return false;"`,
		},
		{
			name:    "panel titled by name without description",
			view:    ServiceView{Name: "snapclient.service", URL: ":1780", Open: "panel"},
			wantSub: `openServicePanel(':1780', 'snapclient.service')`,
		},
		{
			name:    "panel has no new-tab link",
			view:    ServiceView{Name: "snapclient.service", Description: "Snapcast client", URL: ":1780", Open: "panel"},
			denySub: "openServiceUrl",
		},
		{
			name:    "panel shows a side-panel icon from sm up",
			view:    ServiceView{Name: "snapclient.service", Description: "Snapcast client", URL: ":1780", Open: "panel"},
			wantSub: `<span class="hidden sm:inline"><svg`,
		},
		{
			name:    "panel shows a bottom-sheet icon on phones",
			view:    ServiceView{Name: "snapclient.service", Description: "Snapcast client", URL: ":1780", Open: "panel"},
			wantSub: `<span class="sm:hidden"><svg`,
		},
		{
			name:    "new-tab link has no panel icon",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", URL: ":8080"},
			denySub: "sm:hidden",
		},
		{
			name:    "self opens in this tab",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", URL: ":8080", Open: "self"},
			wantSub: `onclick="openServiceHere(':8080'); return false;"`,
		},
		{
			name:    "self has no new-tab link",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", URL: ":8080", Open: "self"},
			denySub: "openServiceUrl",
		},
		{
			name:    "self shows an app-window icon",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", URL: ":8080", Open: "self"},
			wantSub: `<path d="M2 8h20"/>`,
		},
		{
			name:    "new-tab link has no app-window icon",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", URL: ":8080"},
			denySub: `<path d="M2 8h20"/>`,
		},
		{
			name:    "self has no external-link arrow",
			view:    ServiceView{Name: "mympd.service", Description: "myMPD", URL: ":8080", Open: "self"},
			denySub: "↗",
		},
		{
			name:    "panel has no external-link arrow",
			view:    ServiceView{Name: "snapclient.service", Description: "Snapcast client", URL: ":1780", Open: "panel"},
			denySub: "↗",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "systemd-unit", tt.view); err != nil {
				t.Fatalf("ExecuteTemplate: %v", err)
			}
			out := buf.String()
			if tt.wantSub != "" && !strings.Contains(out, tt.wantSub) {
				t.Errorf("expected %q in output, got:\n%s", tt.wantSub, out)
			}
			if tt.denySub != "" && strings.Contains(out, tt.denySub) {
				t.Errorf("did not expect %q in output, got:\n%s", tt.denySub, out)
			}
		})
	}
}

func TestDashboardTemplate_AdminLink(t *testing.T) {
	tmpl := LoadTemplates()

	tests := []struct {
		name    string
		admin   string
		proxied bool
		wantSub string
		denySub string
	}{
		{
			name:    "admin set renders link",
			admin:   ":8021",
			wantSub: `onclick="openServiceUrl(':8021'); return false;"`,
		},
		{
			name:    "proxied admin renders a same-tab link",
			admin:   "/ui/admin/",
			proxied: true,
			wantSub: `href="/ui/admin/"`,
			denySub: "openServiceUrl",
		},
		{
			name:    "admin unset renders no link",
			denySub: "openServiceUrl",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			view := DashboardView{Title: "Odio", ServerInfo: &ServerInfo{}, Admin: AdminLink{URL: tt.admin, Proxied: tt.proxied}}
			if err := tmpl.ExecuteTemplate(&buf, "dashboard", view); err != nil {
				t.Fatalf("ExecuteTemplate: %v", err)
			}
			out := buf.String()
			if tt.wantSub != "" && !strings.Contains(out, tt.wantSub) {
				t.Errorf("expected %q in output, got:\n%s", tt.wantSub, out)
			}
			if tt.denySub != "" && strings.Contains(out, tt.denySub) {
				t.Errorf("did not expect %q in output, got:\n%s", tt.denySub, out)
			}
		})
	}
}

func TestDashboardTemplate_Power(t *testing.T) {
	tmpl := LoadTemplates()
	for _, power := range []*PowerStatus{nil, {Reboot: true, PowerOff: true}} {
		var buf bytes.Buffer
		view := DashboardView{Title: "Odio", ServerInfo: &ServerInfo{}, Power: power}
		if err := tmpl.ExecuteTemplate(&buf, "dashboard", view); err != nil {
			t.Fatalf("ExecuteTemplate: %v", err)
		}
		if got, want := strings.Contains(buf.String(), `sse-swap="section-power"`), power != nil; got != want {
			t.Errorf("power=%v: section-power rendered = %v, want %v", power, got, want)
		}
	}
}

// A section whose fetch failed (nil data, e.g. /audio while PulseAudio is still
// starting) must not cut the rest of the page off.
func TestDashboardTemplate_FailedFetch(t *testing.T) {
	tmpl := LoadTemplates()
	all := Backends{Bluetooth: true, MPRIS: true, PulseAudio: true, Systemd: true}
	for name, view := range map[string]DashboardView{
		"audio":     {ServerInfo: &ServerInfo{Backends: all}, Bluetooth: &BluetoothView{}},
		"bluetooth": {ServerInfo: &ServerInfo{Backends: all}, Audio: &AudioView{}},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tmpl.ExecuteTemplate(&buf, "dashboard", view); err != nil {
				t.Fatalf("ExecuteTemplate: %v", err)
			}
			for _, want := range []string{`id="section-bluetooth"`, `id="section-audio"`, `id="section-mpris"`, `id="section-systemd"`, "<footer"} {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("missing %q", want)
				}
			}
		})
	}
}

// The panel lives outside the SSE-swapped sections: a service update re-renders
// section-systemd, and an iframe inside it would reload on every one.
func TestServicePanelOutsideSSESections(t *testing.T) {
	tmpl := LoadTemplates()
	services := []ServiceView{{Name: "snapclient.service", URL: ":1780", Open: "panel"}}

	var page bytes.Buffer
	view := DashboardView{Title: "Odio", ServerInfo: &ServerInfo{}, Services: services}
	if err := tmpl.ExecuteTemplate(&page, "dashboard", view); err != nil {
		t.Fatalf("ExecuteTemplate dashboard: %v", err)
	}
	if n := strings.Count(page.String(), `id="service-panel"`); n != 1 {
		t.Errorf("dashboard has %d service panels, want 1", n)
	}

	var section bytes.Buffer
	if err := tmpl.ExecuteTemplate(&section, "section-systemd", services); err != nil {
		t.Fatalf("ExecuteTemplate section-systemd: %v", err)
	}
	if strings.Contains(section.String(), "service-panel") {
		t.Error("section-systemd renders the panel, an SSE update would reload its iframe")
	}
}

// TestConvertServices verifies service conversion logic
func TestConvertServices(t *testing.T) {
	tests := []struct {
		name     string
		input    []Service
		expected []ServiceView
	}{
		{
			name:     "empty services",
			input:    []Service{},
			expected: []ServiceView{},
		},
		{
			name: "active service",
			input: []Service{
				{
					Name:        "test.service",
					Description: "Test Service",
					ActiveState: "active",
					SubState:    "running",
				},
			},
			expected: []ServiceView{
				{
					Name:        "test.service",
					Description: "Test Service",
					Active:      true,
					State:       "running",
				},
			},
		},
		{
			name: "service with URL",
			input: []Service{
				{
					Name:        "mympd.service",
					Description: "myMPD",
					ActiveState: "active",
					SubState:    "running",
					Scope:       "user",
					URL:         ":8080",
				},
			},
			expected: []ServiceView{
				{
					Name:        "mympd.service",
					Description: "myMPD",
					Active:      true,
					State:       "running",
					IsUser:      true,
					URL:         ":8080",
				},
			},
		},
		{
			name: "service opened in the panel",
			input: []Service{
				{Name: "snapclient.service", Scope: "user", URL: ":1780", Open: "panel"},
			},
			expected: []ServiceView{
				{Name: "snapclient.service", IsUser: true, URL: ":1780", Open: "panel"},
			},
		},
		{
			name: "inactive service",
			input: []Service{
				{
					Name:        "test.service",
					ActiveState: "inactive",
					SubState:    "dead",
				},
			},
			expected: []ServiceView{
				{
					Name:   "test.service",
					Active: false,
					State:  "dead",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertServices(tt.input)
			if len(result) != len(tt.expected) {
				t.Fatalf("Expected %d services, got %d", len(tt.expected), len(result))
			}
			for i := range result {
				if result[i].Active != tt.expected[i].Active {
					t.Errorf("Service %d: expected active=%v, got %v", i, tt.expected[i].Active, result[i].Active)
				}
				if result[i].URL != tt.expected[i].URL {
					t.Errorf("Service %d: expected URL=%q, got %q", i, tt.expected[i].URL, result[i].URL)
				}
			}
		})
	}
}

// TestConvertTracks verifies label fallback, path-escaped refs and
// current-track matching.
func TestConvertTracks(t *testing.T) {
	tracks := []Track{
		{TrackID: "/org/mpd/track/1", Metadata: map[string]string{"xesam:title": "Song One", "xesam:artist": "Artist"}},
		{TrackID: "/org/mpd/track/2", Metadata: map[string]string{}},
	}

	result := convertTracks(tracks, "/org/mpd/track/2")
	if len(result) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(result))
	}
	if result[0].Label != "Song One" {
		t.Errorf("expected title label 'Song One', got %q", result[0].Label)
	}
	if result[0].Artist != "Artist" {
		t.Errorf("expected artist 'Artist', got %q", result[0].Artist)
	}
	if result[0].Ref != "%2Forg%2Fmpd%2Ftrack%2F1" {
		t.Errorf("expected path-escaped full ID ref, got %q", result[0].Ref)
	}
	if result[1].Label != "2" {
		t.Errorf("expected ID last-segment fallback label '2', got %q", result[1].Label)
	}
	if result[0].Current || !result[1].Current {
		t.Errorf("expected only track 2 current, got %v/%v", result[0].Current, result[1].Current)
	}
}

// TestShowTracklist verifies the toggle threshold: below 2 tracks the
// tracklist view offers nothing over the cover.
func TestShowTracklist(t *testing.T) {
	for count, want := range map[int]bool{0: false, 1: false, 2: true, 3: true} {
		v := PlayerView{Tracks: make([]TrackView, count)}
		if v.ShowTracklist() != want {
			t.Errorf("ShowTracklist with %d tracks: expected %v", count, want)
		}
	}
}

// TestGetPlayersAttachesTracklists verifies that supporting players get their
// tracklist fetched and converted, non-supporting players are left alone, and
// a tracklist fetch failure costs only the tracklist, not the players call.
func TestGetPlayersAttachesTracklists(t *testing.T) {
	playersJSON := `[
		{"bus_name": "org.mpris.MediaPlayer2.mpd", "playback_status": "Playing",
		 "tracklist_supported": true,
		 "metadata": {"mpris:trackid": "/org/mpd/track/2"}},
		{"bus_name": "org.mpris.MediaPlayer2.spotify", "playback_status": "Playing",
		 "metadata": {}},
		{"bus_name": "org.mpris.MediaPlayer2.broken", "playback_status": "Playing",
		 "tracklist_supported": true,
		 "metadata": {}}
	]`
	tracklistJSON := `{"can_edit_tracks": true, "tracks": [
		{"track_id": "/org/mpd/track/1", "metadata": {"xesam:title": "One"}},
		{"track_id": "/org/mpd/track/2", "metadata": {"xesam:title": "Two"}}
	]}`

	mux := http.NewServeMux()
	mux.HandleFunc("/players", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(playersJSON)); err != nil {
			t.Errorf("write players: %v", err)
		}
	})
	mux.HandleFunc("/players/org.mpris.MediaPlayer2.mpd/tracklist", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(tracklistJSON)); err != nil {
			t.Errorf("write tracklist: %v", err)
		}
	})
	mux.HandleFunc("/players/org.mpris.MediaPlayer2.broken/tracklist", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	views, err := NewAPIClient(testAPIPort(t, server)).GetPlayers()
	if err != nil {
		t.Fatalf("GetPlayers failed: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("expected 3 players, got %d", len(views))
	}

	mpd := views[0]
	if !mpd.CanEditTracks {
		t.Error("expected mpd CanEditTracks true")
	}
	if len(mpd.Tracks) != 2 {
		t.Fatalf("expected 2 mpd tracks, got %d", len(mpd.Tracks))
	}
	if mpd.Tracks[0].Current || !mpd.Tracks[1].Current {
		t.Errorf("expected only track 2 current, got %v/%v", mpd.Tracks[0].Current, mpd.Tracks[1].Current)
	}
	if len(views[1].Tracks) != 0 {
		t.Errorf("expected no tracks for non-supporting player, got %d", len(views[1].Tracks))
	}
	if len(views[2].Tracks) != 0 || views[2].CanEditTracks {
		t.Errorf("expected failed tracklist fetch to leave player untouched, got %d tracks", len(views[2].Tracks))
	}
}

// TestMprisPlayerTracklistRendering verifies the toggle and tracklist only
// render with at least 2 tracks, and remove buttons only when editable.
func TestMprisPlayerTracklistRendering(t *testing.T) {
	tmpl := LoadTemplates()
	twoTracks := []TrackView{
		{Ref: "%2Fa%2F1", Label: "One", Current: true},
		{Ref: "%2Fa%2F2", Label: "Two"},
	}

	render := func(t *testing.T, v PlayerView) string {
		t.Helper()
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "mpris-player", v); err != nil {
			t.Fatalf("render failed: %v", err)
		}
		return buf.String()
	}

	t.Run("editable tracklist renders toggle, rows and removes", func(t *testing.T) {
		html := render(t, PlayerView{Name: "p", State: "Playing", Tracks: twoTracks, CanEditTracks: true})
		for _, want := range []string{
			"player-view-toggle",
			"tracklist-current",
			"tracklist-remove",
			`hx-post="/players/p/tracklist/goto/%2Fa%2F1"`,
			`hx-post="/players/p/tracklist/remove/%2Fa%2F2"`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("expected rendered card to contain %q", want)
			}
		}
	})

	t.Run("read-only tracklist has no remove buttons", func(t *testing.T) {
		html := render(t, PlayerView{Name: "p", State: "Playing", Tracks: twoTracks})
		if !strings.Contains(html, "tracklist-goto") {
			t.Error("expected tracklist rows")
		}
		if strings.Contains(html, "tracklist-remove") {
			t.Error("expected no remove buttons when CanEditTracks is false")
		}
	})

	t.Run("single track renders neither toggle nor tracklist", func(t *testing.T) {
		html := render(t, PlayerView{Name: "p", State: "Playing", Tracks: twoTracks[:1]})
		for _, banned := range []string{"player-view-toggle", "tracklist-goto"} {
			if strings.Contains(html, banned) {
				t.Errorf("expected no %q with a single track", banned)
			}
		}
	})
}

func TestServiceViewLabel(t *testing.T) {
	if got := (ServiceView{Name: "mympd.service", Description: "myMPD"}).Label(); got != "myMPD" {
		t.Errorf("Label() = %q, want description", got)
	}
	if got := (ServiceView{Name: "mympd.service"}).Label(); got != "mympd.service" {
		t.Errorf("Label() = %q, want name fallback", got)
	}
}

func TestSSETargetsAreMorphed(t *testing.T) {
	targets := 0
	err := fs.WalkDir(templatesFS, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		src, err := templatesFS.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if !strings.Contains(line, "sse-swap=") {
				continue
			}
			targets++
			if !strings.Contains(line, `hx-swap="morph:innerHTML"`) {
				t.Errorf("%s:%d: sse-swap target without a morph swap: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if targets == 0 {
		t.Fatal("no sse-swap target found in the templates")
	}
}

func TestBluetoothDevicesOpenWhileScanning(t *testing.T) {
	tmpl := LoadTemplates()
	for _, scanning := range []bool{true, false} {
		view := &BluetoothView{
			Powered:  true,
			Scanning: scanning,
			Devices:  []BluetoothDevice{{Address: "40:C1:F6:D4:67:88", Name: "JBL Go 3"}},
		}
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, "section-bluetooth", view); err != nil {
			t.Fatalf("ExecuteTemplate: %v", err)
		}
		got := strings.Contains(buf.String(), `<details id="bluetooth-devices" class="player-card" open>`)
		if got != scanning {
			t.Errorf("scanning=%v: device list open = %v", scanning, got)
		}
	}
}

// Idiomorph matches nodes by id: without one, removing a row morphs every later row.
func TestListRowsCarryIDs(t *testing.T) {
	tmpl := LoadTemplates()
	tests := []struct {
		tmpl string
		data any
		want []string
	}{
		{"section-pulseaudio", &AudioView{
			DefaultSink: &AudioOutput{Name: "sink0"},
			Clients:     []AudioClient{{Index: 7, Name: "Playback"}, {Index: 9, Name: "Playback"}},
		}, []string{`id="audio-client-7"`, `id="audio-client-9"`, `<details id="sink-dropdown"`}},
		{"section-systemd", []ServiceView{{Name: "mpd.service", IsUser: true}, {Name: "mpd.service"}},
			[]string{`id="service-user-mpd.service"`, `id="service-system-mpd.service"`}},
		{"section-bluetooth", &BluetoothView{Devices: []BluetoothDevice{{Address: "40:C1:F6:D4:67:88"}}},
			[]string{`id="bt-40:C1:F6:D4:67:88"`}},
		{"mpris-tracklist", PlayerView{Name: "org.mpris.MediaPlayer2.mpd", Tracks: []TrackView{{Ref: "%2Ft%2F1"}, {Ref: "%2Ft%2F2"}}},
			[]string{`id="track-org.mpris.MediaPlayer2.mpd-%2Ft%2F1"`, `id="track-org.mpris.MediaPlayer2.mpd-%2Ft%2F2"`}},
	}
	for _, tt := range tests {
		var buf bytes.Buffer
		if err := tmpl.ExecuteTemplate(&buf, tt.tmpl, tt.data); err != nil {
			t.Fatalf("%s: %v", tt.tmpl, err)
		}
		for _, w := range tt.want {
			if !strings.Contains(buf.String(), w) {
				t.Errorf("%s: expected %s in:\n%s", tt.tmpl, w, buf.String())
			}
		}
	}
}

// See the htmx:trigger note in odio.js.
func TestOptimisticHandlersRunOnTrigger(t *testing.T) {
	found := 0
	err := fs.WalkDir(templatesFS, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		src, err := templatesFS.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if !strings.Contains(line, `="optimistic`) {
				continue
			}
			found++
			attr := strings.TrimSpace(line)
			if !strings.HasPrefix(attr, `hx-on::trigger="optimistic`) && !strings.HasPrefix(attr, `hx-on:change="optimisticSeek`) {
				t.Errorf("%s:%d: optimistic handler not on htmx:trigger: %s", path, i+1, attr)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("no optimistic handler found in the templates")
	}
}

// The volume an MPRIS player had before a mute is kept by the page, keyed by
// player: rendered into the button it would be reset by every update, and the
// unmute would then restore whatever the template says.
func TestMprisMuteButtonNamesItsPlayer(t *testing.T) {
	tmpl := LoadTemplates()
	vol := 0.0
	var buf bytes.Buffer
	err := tmpl.ExecuteTemplate(&buf, "mpris-player", PlayerView{Name: "org.mpris.MediaPlayer2.mpd", Volume: &vol})
	if err != nil {
		t.Fatalf("ExecuteTemplate: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `data-player="org.mpris.MediaPlayer2.mpd"`) {
		t.Errorf("mute button should name its player, got:\n%s", out)
	}
	if strings.Contains(out, "data-prev-volume") {
		t.Errorf("the previous volume must not be rendered, got:\n%s", out)
	}
}
