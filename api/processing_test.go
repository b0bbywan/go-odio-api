package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
)

func TestWithProcessing(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "applied", want: http.StatusAccepted},
		{name: "unknown feature", err: &pulseaudio.NotFoundError{Resource: "processing feature", Name: "reverb"}, want: http.StatusNotFound},
		{name: "not connected", err: &pulseaudio.NotReadyError{Message: "not ready"}, want: http.StatusServiceUnavailable},
		{name: "feature in error", err: errors.New("module initialization failed"), want: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			mux := http.NewServeMux()
			mux.HandleFunc("POST /audio/processing/{feature}/enable", withProcessing(func(feature string) error {
				got = feature
				return tt.err
			}))
			w := httptest.NewRecorder()

			mux.ServeHTTP(w, httptest.NewRequest("POST", "/audio/processing/network_sink/enable", nil))

			if got != "network_sink" {
				t.Errorf("feature = %q, want network_sink", got)
			}
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

// The group's handlers without a processing layer are all disabled: 403, not
// a crash, and a malformed body is still rejected before anything else.
func TestMultiOutputHandlers(t *testing.T) {
	pa := &pulseaudio.PulseAudioBackend{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /audio/multi_output/{output}/enable", MultiOutputEnableHandler(pa))
	mux.HandleFunc("POST /audio/multi_output/{output}/delay", MultiOutputDelayHandler(pa))

	tests := []struct {
		name        string
		target      string
		body        string
		contentType string
		want        int
	}{
		{name: "enable disabled", target: "/audio/multi_output/snapin/enable", want: http.StatusForbidden},
		{name: "enable with body disabled", target: "/audio/multi_output/snapin/enable",
			body: `{"delay_ms":100}`, contentType: "application/json", want: http.StatusForbidden},
		{name: "delay disabled", target: "/audio/multi_output/snapin/delay",
			body: `{"delay_ms":100}`, contentType: "application/json", want: http.StatusForbidden},
		{name: "bad json rejected", target: "/audio/multi_output/snapin/delay",
			body: `{`, contentType: "application/json", want: http.StatusBadRequest},
		{name: "wrong content type", target: "/audio/multi_output/snapin/delay",
			body: `{"delay_ms":100}`, contentType: "text/plain", want: http.StatusUnsupportedMediaType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", tt.target, strings.NewReader(tt.body))
			if tt.contentType != "" {
				r.Header.Set("Content-Type", tt.contentType)
			}

			mux.ServeHTTP(w, r)

			if w.Code != tt.want {
				t.Errorf("status = %d, want %d (%s)", w.Code, tt.want, w.Body.String())
			}
		})
	}
}

// A rejected membership is a bad request, not a server fault.
func TestHandleAudioError_Validation(t *testing.T) {
	w := httptest.NewRecorder()

	handleAudioError(w, &pulseaudio.ValidationError{Message: "delay 2000 out of range"})

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}
