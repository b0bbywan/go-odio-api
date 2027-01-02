package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
)

// TestAudioHandler tests the GET /audio combined endpoint logic.
// Since AudioHandler depends on a concrete *PulseAudioBackend, we replicate
// the handler logic with test data to verify JSON shape and cache header selection.
func TestAudioHandler(t *testing.T) {
	clients := []pulseaudio.AudioClient{
		{ID: 1, Name: "Firefox", App: "firefox", Volume: 0.8},
		{ID: 2, Name: "Spotify", App: "spotify", Volume: 0.5, Muted: true},
	}
	outputs := []pulseaudio.AudioOutput{
		{Index: 0, Name: "speakers", Description: "Built-in Speakers", Volume: 1.0, Default: true, State: "running"},
	}

	t.Run("returns clients and outputs as JSON", func(t *testing.T) {
		handler := JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return map[string]any{
				"clients": clients,
				"outputs": outputs,
			}, nil
		})

		req := httptest.NewRequest("GET", "/audio", nil)
		w := httptest.NewRecorder()
		handler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type = %s, want application/json", ct)
		}

		var result map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatalf("failed to unmarshal: %v", err)
		}
		if _, ok := result["clients"]; !ok {
			t.Error("response missing 'clients' key")
		}
		if _, ok := result["outputs"]; !ok {
			t.Error("response missing 'outputs' key")
		}

		var gotClients []pulseaudio.AudioClient
		if err := json.Unmarshal(result["clients"], &gotClients); err != nil {
			t.Fatalf("failed to unmarshal clients: %v", err)
		}
		if len(gotClients) != 2 {
			t.Errorf("clients count = %d, want 2", len(gotClients))
		}

		var gotOutputs []pulseaudio.AudioOutput
		if err := json.Unmarshal(result["outputs"], &gotOutputs); err != nil {
			t.Fatalf("failed to unmarshal outputs: %v", err)
		}
		if len(gotOutputs) != 1 {
			t.Errorf("outputs count = %d, want 1", len(gotOutputs))
		}
	})

	t.Run("returns error on failure", func(t *testing.T) {
		handler := JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return nil, http.ErrServerClosed
		})

		req := httptest.NewRequest("GET", "/audio", nil)
		w := httptest.NewRecorder()
		handler(w, req)

		if w.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", w.Code)
		}
	})
}

// TestAudioHandlerCacheHeader tests that the cache header uses the most recent timestamp.
func TestAudioHandlerCacheHeader(t *testing.T) {
	older := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	newer := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		clientsUpdated time.Time
		outputsUpdated time.Time
		wantHeader     string
	}{
		{
			name:           "outputs newer than clients",
			clientsUpdated: older,
			outputsUpdated: newer,
			wantHeader:     newer.UTC().Format(time.RFC3339),
		},
		{
			name:           "clients newer than outputs",
			clientsUpdated: newer,
			outputsUpdated: older,
			wantHeader:     newer.UTC().Format(time.RFC3339),
		},
		{
			name:           "same timestamps uses clients",
			clientsUpdated: newer,
			outputsUpdated: newer,
			wantHeader:     newer.UTC().Format(time.RFC3339),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
				if tt.outputsUpdated.After(tt.clientsUpdated) {
					setCacheHeader(w, tt.outputsUpdated)
				} else {
					setCacheHeader(w, tt.clientsUpdated)
				}
				return map[string]any{"clients": []any{}, "outputs": []any{}}, nil
			})

			req := httptest.NewRequest("GET", "/audio", nil)
			w := httptest.NewRecorder()
			handler(w, req)

			got := w.Header().Get("X-Cache-Updated-At")
			if got != tt.wantHeader {
				t.Errorf("X-Cache-Updated-At = %q, want %q", got, tt.wantHeader)
			}
		})
	}
}

// TestHandleAudioError tests the centralized audio error handler.
func TestHandleAudioError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode int
		wantBody string
	}{
		{
			name:     "no error returns 202 Accepted",
			err:      nil,
			wantCode: http.StatusAccepted,
		},
		{
			name:     "DisabledError returns 403 Forbidden",
			err:      &pulseaudio.DisabledError{Feature: "cookie"},
			wantCode: http.StatusForbidden,
			wantBody: "cookie is disabled",
		},
		{
			name:     "NotFoundError returns 404 Not Found",
			err:      &pulseaudio.NotFoundError{Resource: "sink", Name: "test-sink"},
			wantCode: http.StatusNotFound,
			wantBody: "sink not found: test-sink",
		},
		{
			name:     "NotReadyError returns 503 Service Unavailable",
			err:      &pulseaudio.NotReadyError{Message: "output cache not ready"},
			wantCode: http.StatusServiceUnavailable,
			wantBody: "output cache not ready",
		},
		{
			name:     "generic error returns 500 Internal Server Error",
			err:      errors.New("pulse connection lost"),
			wantCode: http.StatusInternalServerError,
			wantBody: "pulse connection lost",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handleAudioError(w, tt.err)

			if w.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantCode)
			}
			if tt.wantBody != "" {
				body := w.Body.String()
				if !strings.Contains(body, tt.wantBody) {
					t.Errorf("body = %q, want to contain %q", body, tt.wantBody)
				}
			}
		})
	}
}

// TestWithOutput tests the middleware for extracting output from path.
func TestWithOutput(t *testing.T) {
	tests := []struct {
		name           string
		output         string
		wantStatusCode int
		wantBodyMatch  string
		wantCalls      int
	}{
		{
			name:           "valid output is passed to next handler",
			output:         "alsa_output.pci-0000_00_1f.3.analog-stereo",
			wantStatusCode: http.StatusOK,
			wantCalls:      1,
		},
		{
			name:           "empty output returns 404 Not Found",
			output:         "",
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch:  "missing output",
			wantCalls:      0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var receivedOutput string

			nextFunc := func(w http.ResponseWriter, r *http.Request, output string) {
				calls++
				receivedOutput = output
				w.WriteHeader(http.StatusOK)
			}

			handler := withOutput(nextFunc)

			req := httptest.NewRequest("POST", "/audio/outputs/"+tt.output+"/mute", nil)
			req.SetPathValue("output", tt.output)
			w := httptest.NewRecorder()

			handler(w, req)

			if w.Code != tt.wantStatusCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantStatusCode)
			}

			if calls != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tt.wantCalls)
			}

			if tt.wantCalls > 0 && receivedOutput != tt.output {
				t.Errorf("output = %q, want %q", receivedOutput, tt.output)
			}

			if tt.wantBodyMatch != "" {
				body := w.Body.String()
				if !strings.Contains(body, tt.wantBodyMatch) {
					t.Errorf("body = %q, want to contain %q", body, tt.wantBodyMatch)
				}
			}
		})
	}
}

// TestWithSink tests the middleware for extracting sink from path
func TestWithSink(t *testing.T) {
	tests := []struct {
		name           string
		sink           string
		wantStatusCode int
		wantBodyMatch  string
		wantCalls      int
	}{
		{
			name:           "valid sink is passed to next handler",
			sink:           "alsa_output.pci-0000_00_1f.3.analog-stereo",
			wantStatusCode: http.StatusOK,
			wantCalls:      1,
		},
		{
			name:           "empty sink returns 404 Not Found",
			sink:           "",
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch:  "missing sink",
			wantCalls:      0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var receivedSink string

			nextFunc := func(w http.ResponseWriter, r *http.Request, sink string) {
				calls++
				receivedSink = sink
				w.WriteHeader(http.StatusOK)
			}

			handler := withSink(nextFunc)

			req := httptest.NewRequest("POST", "/audio/sinks/"+tt.sink+"/mute", nil)
			req.SetPathValue("sink", tt.sink)
			w := httptest.NewRecorder()

			handler(w, req)

			if w.Code != tt.wantStatusCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantStatusCode)
			}

			if calls != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tt.wantCalls)
			}

			if tt.wantCalls > 0 && receivedSink != tt.sink {
				t.Errorf("sink = %q, want %q", receivedSink, tt.sink)
			}

			if tt.wantBodyMatch != "" {
				body := w.Body.String()
				if !strings.Contains(body, tt.wantBodyMatch) {
					t.Errorf("body = %q, want to contain %q", body, tt.wantBodyMatch)
				}
			}
		})
	}
}

func TestWithSinkAction(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "applied", want: http.StatusAccepted},
		{name: "sink not found", err: &pulseaudio.NotFoundError{Resource: "client", Name: "speakers"}, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			handler := withSinkAction(func(sink string) error {
				got = append(got, sink)
				return tt.err
			})

			req := httptest.NewRequest("POST", "/audio/clients/speakers/mute", nil)
			req.SetPathValue("sink", "speakers")
			w := httptest.NewRecorder()

			handler(w, req)

			if want := []string{"speakers"}; !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %q, want %q", got, want)
			}
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestWithOutputAction(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "applied", want: http.StatusAccepted},
		{name: "output not found", err: &pulseaudio.NotFoundError{Resource: "sink", Name: "speakers"}, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			handler := withOutputAction(func(output string) error {
				got = append(got, output)
				return tt.err
			})

			req := httptest.NewRequest("POST", "/audio/outputs/speakers/mute", nil)
			req.SetPathValue("output", "speakers")
			w := httptest.NewRecorder()

			handler(w, req)

			if want := []string{"speakers"}; !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %q, want %q", got, want)
			}
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestMuteMasterHandler(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "applied", want: http.StatusAccepted},
		{name: "not connected", err: &pulseaudio.NotReadyError{Message: "not ready"}, want: http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			handler := MuteMasterHandler(func() error {
				calls++
				return tt.err
			})
			w := httptest.NewRecorder()

			handler(w, httptest.NewRequest("POST", "/audio/server/mute", nil))

			if calls != 1 {
				t.Errorf("calls = %d, want 1", calls)
			}
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestSetVolumeHandlers(t *testing.T) {
	handlers := []struct {
		name       string
		newHandler func(record func(args ...any) error) http.HandlerFunc
		wantArgs   []any
	}{
		{
			name: "master",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetVolumeMasterHandler(func(volume float32) error {
					return record(volume)
				})
			},
			wantArgs: []any{float32(0.35)},
		},
		{
			name: "client",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetVolumeClientHandler(func(sink string, volume float32) error {
					return record(sink, volume)
				})
			},
			wantArgs: []any{"firefox", float32(0.35)},
		},
		{
			name: "output",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetVolumeOutputHandler(func(output string, volume float32) error {
					return record(output, volume)
				})
			},
			wantArgs: []any{"speakers", float32(0.35)},
		},
	}

	for _, h := range handlers {
		tests := []struct {
			name      string
			body      string
			err       error
			wantCode  int
			wantCalls [][]any
		}{
			{name: "valid volume", body: `{"volume":0.35}`, wantCode: http.StatusAccepted, wantCalls: [][]any{h.wantArgs}},
			{name: "not found", body: `{"volume":0.35}`, err: &pulseaudio.NotFoundError{Resource: "sink", Name: "speakers"}, wantCode: http.StatusNotFound, wantCalls: [][]any{h.wantArgs}},
			{name: "volume above 1", body: `{"volume":1.01}`, wantCode: http.StatusBadRequest},
			{name: "volume below 0", body: `{"volume":-0.01}`, wantCode: http.StatusBadRequest},
		}
		for _, tt := range tests {
			t.Run(h.name+"/"+tt.name, func(t *testing.T) {
				var calls [][]any
				handler := h.newHandler(func(args ...any) error {
					calls = append(calls, args)
					return tt.err
				})

				req := httptest.NewRequest("POST", "/", strings.NewReader(tt.body))
				req.Header.Set("Content-Type", "application/json")
				req.SetPathValue("sink", "firefox")
				req.SetPathValue("output", "speakers")
				w := httptest.NewRecorder()

				handler(w, req)

				if w.Code != tt.wantCode {
					t.Errorf("status = %d, want %d", w.Code, tt.wantCode)
				}
				if !reflect.DeepEqual(calls, tt.wantCalls) {
					t.Errorf("calls = %#v, want %#v", calls, tt.wantCalls)
				}
			})
		}
	}
}

func TestCookieHandler(t *testing.T) {
	tests := []struct {
		name            string
		data            []byte
		err             error
		wantCode        int
		wantBody        string
		wantContentType string
		wantDisposition string
	}{
		{
			name:            "serves the cookie as an attachment",
			data:            []byte{0x00, 0xff, 0x10, 'c'},
			wantCode:        http.StatusOK,
			wantBody:        "\x00\xff\x10c",
			wantContentType: "application/octet-stream",
			wantDisposition: `attachment; filename="cookie"`,
		},
		{
			name:            "disabled returns 403",
			err:             &pulseaudio.DisabledError{Feature: "cookie"},
			wantCode:        http.StatusForbidden,
			wantBody:        "cookie is disabled\n",
			wantContentType: "text/plain; charset=utf-8",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := CookieHandler(func() ([]byte, error) { return tt.data, tt.err })
			w := httptest.NewRecorder()

			handler(w, httptest.NewRequest("GET", "/audio/cookie", nil))

			if w.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantCode)
			}
			if got := w.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
			if got := w.Header().Get("Content-Type"); got != tt.wantContentType {
				t.Errorf("Content-Type = %q, want %q", got, tt.wantContentType)
			}
			if got := w.Header().Get("Content-Disposition"); got != tt.wantDisposition {
				t.Errorf("Content-Disposition = %q, want %q", got, tt.wantDisposition)
			}
		})
	}
}
