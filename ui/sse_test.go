package ui

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/b0bbywan/go-odio-api/backend"
	"github.com/b0bbywan/go-odio-api/events"
)

func testAPIPort(t *testing.T, server *httptest.Server) int {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func newTestHandler(b *backend.Broadcaster) *Handler {
	return &Handler{
		tmpl:        LoadTemplates(),
		client:      NewAPIClient(0), // port 0 — API calls will fail, but that's expected in tests
		broadcaster: b,
	}
}

func TestSSEEvents_ContentType(t *testing.T) {
	upstream := make(chan events.Event)
	b := backend.NewBroadcaster(context.Background(), upstream)
	h := newTestHandler(b)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/ui/events", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.SSEEvents(w, req)
	}()

	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done

	resp := w.Result()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	if ct != "text/event-stream" {
		t.Errorf("expected Content-Type text/event-stream, got %q", ct)
	}
}

// The response must reach the client before any event, or EventSource's open
// waits for the next event.
func TestSSEEvents_HeadersFlushedBeforeAnyEvent(t *testing.T) {
	upstream := make(chan events.Event)
	b := backend.NewBroadcaster(context.Background(), upstream)
	server := httptest.NewServer(http.HandlerFunc(newTestHandler(b).SSEEvents))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("no response before any event: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
}

// player.position events are intentionally NOT mapped to a section refresh:
// the seeker is interpolated client-side, so re-rendering on every heartbeat
// tick (5s) would just make the card flicker.
func TestSSEEvents_PlayerPositionDoesNotTriggerMPRIS(t *testing.T) {
	upstream := make(chan events.Event, 4)
	b := backend.NewBroadcaster(context.Background(), upstream)

	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/players", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte("[]")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	apiServer := httptest.NewServer(apiMux)
	defer apiServer.Close()

	h := &Handler{
		tmpl:        LoadTemplates(),
		client:      NewAPIClient(testAPIPort(t, apiServer)),
		broadcaster: b,
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/ui/events", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.SSEEvents(w, req)
	}()

	time.Sleep(20 * time.Millisecond)
	upstream <- events.Event{Type: events.TypePlayerPosition, Data: "pos"}
	time.Sleep(350 * time.Millisecond)
	cancel()
	<-done

	body := w.Body.String()
	if strings.Contains(body, "event: section-mpris") {
		t.Errorf("expected no section-mpris SSE event for player.position, got: %s", body)
	}
}

func TestSSEEvents_DebounceCoalesces(t *testing.T) {
	upstream := make(chan events.Event, 16)
	b := backend.NewBroadcaster(context.Background(), upstream)

	// Use a real API server to serve section data
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/players", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte("[]")); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	apiServer := httptest.NewServer(apiMux)
	defer apiServer.Close()

	apiPort := testAPIPort(t, apiServer)

	h := &Handler{
		tmpl:        LoadTemplates(),
		client:      NewAPIClient(apiPort),
		broadcaster: b,
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/ui/events", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.SSEEvents(w, req)
	}()

	// Let the handler subscribe to the broadcaster
	time.Sleep(20 * time.Millisecond)

	// Send 5 rapid player events — should coalesce into 1 SSE event
	for i := 0; i < 5; i++ {
		upstream <- events.Event{Type: events.TypePlayerUpdated, Data: "test"}
	}

	// Wait for one debounce cycle
	time.Sleep(350 * time.Millisecond)
	cancel()
	<-done

	body := w.Body.String()
	count := strings.Count(body, "event: section-mpris")
	if count != 1 {
		t.Errorf("expected 1 coalesced section-mpris event, got %d\nbody: %s", count, body)
	}
}

// TestSSEEvents_UpgradeFailedRendersFailBadge locks the end-to-end failed path:
// an upgrade.info event re-fetches GET /upgrade, and a run in the "failed" state
// must render the alert-icon fail badge.
func TestSSEEvents_UpgradeFailedRendersFailBadge(t *testing.T) {
	upstream := make(chan events.Event, 4)
	b := backend.NewBroadcaster(context.Background(), upstream)

	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/upgrade", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`{"current":"1.0","latest":"1.1","upgrade_available":true,` +
			`"can_upgrade":true,"run":{"state":"failed"}}`)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	apiServer := httptest.NewServer(apiMux)
	defer apiServer.Close()

	h := &Handler{
		tmpl:        LoadTemplates(),
		client:      NewAPIClient(testAPIPort(t, apiServer)),
		broadcaster: b,
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/ui/events", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.SSEEvents(w, req)
	}()

	time.Sleep(20 * time.Millisecond)
	upstream <- events.Event{Type: events.TypeUpgradeInfo, Data: "test"}
	time.Sleep(350 * time.Millisecond)
	cancel()
	<-done

	body := w.Body.String()
	if !strings.Contains(body, "event: section-upgrade") {
		t.Fatalf("expected a section-upgrade SSE event, got: %s", body)
	}
	if !strings.Contains(body, "m21.73 18-8-14") {
		t.Errorf("failed run should render the alert-icon fail badge, got: %s", body)
	}
}

func TestSSEEvents_EventMapping(t *testing.T) {
	tests := []struct {
		name         string
		eventType    string
		apiEndpoint  string
		apiResponse  string
		wantSSEEvent string
	}{
		{
			name:         "player.updated maps to section-mpris",
			eventType:    events.TypePlayerUpdated,
			apiEndpoint:  "/players",
			apiResponse:  "[]",
			wantSSEEvent: "event: section-mpris",
		},
		{
			name:         "player.added maps to section-mpris",
			eventType:    events.TypePlayerAdded,
			apiEndpoint:  "/players",
			apiResponse:  "[]",
			wantSSEEvent: "event: section-mpris",
		},
		{
			name:         "player.removed maps to section-mpris",
			eventType:    events.TypePlayerRemoved,
			apiEndpoint:  "/players",
			apiResponse:  "[]",
			wantSSEEvent: "event: section-mpris",
		},
		{
			name:         "audio.processing.updated maps to section-audio",
			eventType:    events.TypeAudioProcessing,
			apiEndpoint:  "/audio",
			apiResponse:  `{"kind":"pulseaudio","clients":[],"outputs":[],"processing":[{"name":"mono","state":"active"}]}`,
			wantSSEEvent: "event: section-audio",
		},
		{
			name:         "upgrade.info maps to section-upgrade",
			eventType:    events.TypeUpgradeInfo,
			apiEndpoint:  "/upgrade",
			apiResponse:  `{"current":"1.0","latest":"1.1","upgrade_available":true,"checked_at":"2026-06-15T20:46:34Z"}`,
			wantSSEEvent: "event: section-upgrade",
		},
		{
			name:         "input.updated maps to section-input",
			eventType:    events.TypeInputUpdated,
			apiEndpoint:  "/input",
			apiResponse:  `{"devices":[{"path":"/dev/input/event0","name":"vc4-hdmi","kind":"cec","state":"active"}],"bindings":[]}`,
			wantSSEEvent: "event: section-input",
		},
		{
			name:         "power.updated maps to section-power",
			eventType:    events.TypePowerUpdated,
			apiEndpoint:  "/power",
			apiResponse:  `{"reboot":true,"power_off":true,"reboot_required":true,"reboot_required_by":["dbus"]}`,
			wantSSEEvent: "event: section-power",
		},
		{
			name:         "upgrade.progress maps to upgrade-progress",
			eventType:    events.TypeUpgradeProgress,
			apiEndpoint:  "/upgrade",
			apiResponse:  `{"current":"1.0","latest":"1.1","upgrade_available":true,"run":{"state":"running","percent":42}}`,
			wantSSEEvent: "event: upgrade-progress",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := make(chan events.Event, 4)
			b := backend.NewBroadcaster(context.Background(), upstream)

			apiMux := http.NewServeMux()
			apiMux.HandleFunc(tt.apiEndpoint, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := w.Write([]byte(tt.apiResponse)); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
				}
			})
			apiServer := httptest.NewServer(apiMux)
			defer apiServer.Close()

			apiPort := testAPIPort(t, apiServer)

			h := &Handler{
				tmpl:        LoadTemplates(),
				client:      NewAPIClient(apiPort),
				broadcaster: b,
			}

			ctx, cancel := context.WithCancel(context.Background())
			req := httptest.NewRequest(http.MethodGet, "/ui/events", nil).WithContext(ctx)
			w := httptest.NewRecorder()

			done := make(chan struct{})
			go func() {
				defer close(done)
				h.SSEEvents(w, req)
			}()

			time.Sleep(20 * time.Millisecond)
			upstream <- events.Event{Type: tt.eventType, Data: "test"}
			time.Sleep(350 * time.Millisecond)
			cancel()
			<-done

			body := w.Body.String()
			if !strings.Contains(body, tt.wantSSEEvent) {
				t.Errorf("expected %q in response, got: %s", tt.wantSSEEvent, body)
			}

			// Verify it contains data lines (HTML)
			scanner := bufio.NewScanner(strings.NewReader(body))
			hasData := false
			for scanner.Scan() {
				if strings.HasPrefix(scanner.Text(), "data: ") {
					hasData = true
					break
				}
			}
			if !hasData {
				t.Errorf("expected data: lines in SSE response, got: %s", body)
			}
		})
	}
}

// sseEventNames lists the SSE event names of a stream body, in order.
func sseEventNames(body string) []string {
	var names []string
	for _, line := range strings.Split(body, "\n") {
		if name, ok := strings.CutPrefix(line, "event: "); ok {
			names = append(names, name)
		}
	}
	return names
}

// streamSSE runs SSEEvents against a fake API for d and returns the body.
func streamSSE(t *testing.T, apiMux *http.ServeMux, d time.Duration) string {
	t.Helper()
	b := backend.NewBroadcaster(context.Background(), make(chan events.Event))
	apiServer := httptest.NewServer(apiMux)
	defer apiServer.Close()

	h := &Handler{
		tmpl:        LoadTemplates(),
		client:      NewAPIClient(testAPIPort(t, apiServer)),
		broadcaster: b,
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/ui/events", nil).WithContext(ctx)
	w := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.SSEEvents(w, req)
	}()
	time.Sleep(d)
	cancel()
	<-done
	return w.Body.String()
}

func serveJSON(mux *http.ServeMux, path, body string) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
}

// A stream opens with one event per section the page holds, and nothing for a
// disabled backend: no event has to happen for the page to be current.
func TestSSEEvents_SnapshotOnConnect(t *testing.T) {
	apiMux := http.NewServeMux()
	serveJSON(apiMux, "/server", `{"backends":{"mpris":true,"systemd":true,"power":true}}`)
	serveJSON(apiMux, "/players", "[]")
	serveJSON(apiMux, "/services", "[]")
	serveJSON(apiMux, "/power", `{"reboot":true,"power_off":true}`)
	// Disabled backends: a fetch would show up as a failed section, not a 404.
	for _, path := range []string{"/audio", "/bluetooth", "/upgrade", "/input"} {
		apiMux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("disabled backend fetched: %s", r.URL.Path)
		})
	}

	got := sseEventNames(streamSSE(t, apiMux, 350*time.Millisecond))
	want := []string{"section-mpris", "section-systemd", "section-power"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("snapshot events = %v, want %v", got, want)
	}
}

// A section whose fetch fails is retried on the next ticks instead of staying
// stale until its next event.
func TestSSEEvents_RetriesFailedSection(t *testing.T) {
	apiMux := http.NewServeMux()
	serveJSON(apiMux, "/server", `{"backends":{"mpris":true}}`)
	calls := 0
	apiMux.HandleFunc("/players", func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "not yet", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	})

	got := sseEventNames(streamSSE(t, apiMux, 550*time.Millisecond))
	if len(got) != 1 || got[0] != "section-mpris" {
		t.Errorf("events = %v, want one section-mpris after a retry", got)
	}
}

// A section that keeps failing is dropped after maxSectionAttempts, so a
// broken backend is not polled on every tick.
func TestSSEEvents_GivesUpOnFailingSection(t *testing.T) {
	apiMux := http.NewServeMux()
	serveJSON(apiMux, "/server", `{"backends":{"mpris":true}}`)
	calls := make(chan struct{}, 16)
	apiMux.HandleFunc("/players", func(w http.ResponseWriter, r *http.Request) {
		calls <- struct{}{}
		http.Error(w, "down", http.StatusServiceUnavailable)
	})

	body := streamSSE(t, apiMux, 1100*time.Millisecond)
	if got := sseEventNames(body); len(got) != 0 {
		t.Errorf("events = %v, want none", got)
	}
	if len(calls) != maxSectionAttempts {
		t.Errorf("fetched %d times, want %d", len(calls), maxSectionAttempts)
	}
}
