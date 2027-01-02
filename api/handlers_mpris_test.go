package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/b0bbywan/go-odio-api/backend/mpris"
)

func TestCoverHandler(t *testing.T) {
	// Create a temp file to serve as local cover art
	tmpDir := t.TempDir()
	coverPath := filepath.Join(tmpDir, "cover.jpg")
	if err := os.WriteFile(coverPath, []byte("fake-image-data"), 0644); err != nil {
		t.Fatal(err)
	}

	// Path containing a space — MPRIS daemons percent-encode it per RFC 3986.
	encodedDir := filepath.Join(tmpDir, "Transmission pirate")
	if err := os.Mkdir(encodedDir, 0755); err != nil {
		t.Fatal(err)
	}
	encodedCoverPath := filepath.Join(encodedDir, "folder.jpg")
	if err := os.WriteFile(encodedCoverPath, []byte("encoded-image-data"), 0644); err != nil {
		t.Fatal(err)
	}
	encodedArtUrl := "file://" + strings.ReplaceAll(encodedCoverPath, " ", "%20")

	tests := []struct {
		name           string
		busName        string
		getPlayer      func(string) (*mpris.Player, error)
		wantStatusCode int
		wantLocation   string
		wantBody       string
	}{
		{
			name:    "player not found returns error",
			busName: "org.mpris.MediaPlayer2.missing",
			getPlayer: func(busName string) (*mpris.Player, error) {
				return nil, &mpris.PlayerNotFoundError{BusName: busName}
			},
			wantStatusCode: http.StatusNotFound,
			wantBody:       "player not found",
		},
		{
			name:    "no artUrl returns 404",
			busName: "org.mpris.MediaPlayer2.mpd",
			getPlayer: func(string) (*mpris.Player, error) {
				return &mpris.Player{Metadata: map[string]string{}}, nil
			},
			wantStatusCode: http.StatusNotFound,
		},
		{
			name:    "file:// URL serves file",
			busName: "org.mpris.MediaPlayer2.mpd",
			getPlayer: func(string) (*mpris.Player, error) {
				return &mpris.Player{Metadata: map[string]string{
					"mpris:artUrl": "file://" + coverPath,
				}}, nil
			},
			wantStatusCode: http.StatusOK,
			wantBody:       "fake-image-data",
		},
		{
			name:    "file:// URL with percent-encoded path serves file",
			busName: "org.mpris.MediaPlayer2.mpd",
			getPlayer: func(string) (*mpris.Player, error) {
				return &mpris.Player{Metadata: map[string]string{
					"mpris:artUrl": encodedArtUrl,
				}}, nil
			},
			wantStatusCode: http.StatusOK,
			wantBody:       "encoded-image-data",
		},
		{
			name:    "http:// URL redirects",
			busName: "org.mpris.MediaPlayer2.spotify",
			getPlayer: func(string) (*mpris.Player, error) {
				return &mpris.Player{Metadata: map[string]string{
					"mpris:artUrl": "https://i.scdn.co/image/abc123",
				}}, nil
			},
			wantStatusCode: http.StatusTemporaryRedirect,
			wantLocation:   "https://i.scdn.co/image/abc123",
		},
		{
			name:    "unknown scheme returns 404",
			busName: "org.mpris.MediaPlayer2.vlc",
			getPlayer: func(string) (*mpris.Player, error) {
				return &mpris.Player{Metadata: map[string]string{
					"mpris:artUrl": "ftp://example.com/cover.jpg",
				}}, nil
			},
			wantStatusCode: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := CoverHandler(tt.getPlayer)

			req := httptest.NewRequest("GET", "/players/"+tt.busName+"/cover", nil)
			req.SetPathValue("player", tt.busName)
			w := httptest.NewRecorder()

			handler(w, req)

			if w.Code != tt.wantStatusCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantStatusCode)
			}

			if tt.wantLocation != "" {
				got := w.Header().Get("Location")
				if got != tt.wantLocation {
					t.Errorf("Location = %q, want %q", got, tt.wantLocation)
				}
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

// TestHandleMPRISError tests the MPRIS error mapping function
func TestHandleMPRISError(t *testing.T) {
	tests := []struct {
		name           string
		err            error
		wantStatusCode int
		wantBodyMatch  string
	}{
		{
			name:           "no error returns 202 Accepted",
			err:            nil,
			wantStatusCode: http.StatusAccepted,
		},
		{
			name: "InvalidBusNameError returns 400 Bad Request",
			err: &mpris.InvalidBusNameError{
				BusName: "invalid",
				Reason:  "contains illegal characters",
			},
			wantStatusCode: http.StatusBadRequest,
			wantBodyMatch:  "invalid player name",
		},
		{
			name: "ValidationError returns 400 Bad Request",
			err: &mpris.ValidationError{
				Field:   "volume",
				Message: "must be between 0 and 1",
			},
			wantStatusCode: http.StatusBadRequest,
			wantBodyMatch:  "volume: must be between 0 and 1",
		},
		{
			name: "PlayerNotFoundError returns 404 Not Found",
			err: &mpris.PlayerNotFoundError{
				BusName: "org.mpris.MediaPlayer2.spotify",
			},
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch:  "player not found",
		},
		{
			name: "CapabilityError returns 403 Forbidden",
			err: &mpris.CapabilityError{
				Required: "CanPlay",
			},
			wantStatusCode: http.StatusForbidden,
			wantBodyMatch:  "action not allowed",
		},
		{
			name: "TracklistUnsupportedError returns 404 Not Found",
			err: &mpris.TracklistUnsupportedError{
				BusName: "org.mpris.MediaPlayer2.firefox",
			},
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch:  "tracklist not supported",
		},
		{
			name:           "generic error returns 500 Internal Server Error",
			err:            http.ErrServerClosed,
			wantStatusCode: http.StatusInternalServerError,
			wantBodyMatch:  "Server closed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handleMPRISError(w, tt.err)

			if w.Code != tt.wantStatusCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantStatusCode)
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

func TestTracklistHandler(t *testing.T) {
	tests := []struct {
		name           string
		getTracklist   func(string) (*mpris.TracklistResponse, error)
		wantStatusCode int
		wantBodyMatch  string
	}{
		{
			name: "success returns 200 with tracks",
			getTracklist: func(string) (*mpris.TracklistResponse, error) {
				return &mpris.TracklistResponse{
					CanEditTracks: true,
					Tracks:        []mpris.Track{{TrackID: "/org/mpris/MediaPlayer2/Track/1"}},
				}, nil
			},
			wantStatusCode: http.StatusOK,
			wantBodyMatch:  `"/org/mpris/MediaPlayer2/Track/1"`,
		},
		{
			name: "empty tracklist returns 200 with empty array",
			getTracklist: func(string) (*mpris.TracklistResponse, error) {
				return &mpris.TracklistResponse{Tracks: []mpris.Track{}}, nil
			},
			wantStatusCode: http.StatusOK,
			wantBodyMatch:  `"tracks":[]`,
		},
		{
			name: "unsupported returns 404",
			getTracklist: func(busName string) (*mpris.TracklistResponse, error) {
				return nil, &mpris.TracklistUnsupportedError{BusName: busName}
			},
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch:  "tracklist not supported",
		},
		{
			name: "player not found returns 404",
			getTracklist: func(busName string) (*mpris.TracklistResponse, error) {
				return nil, &mpris.PlayerNotFoundError{BusName: busName}
			},
			wantStatusCode: http.StatusNotFound,
			wantBodyMatch:  "player not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := TracklistHandler(tt.getTracklist)

			req := httptest.NewRequest("GET", "/players/org.mpris.MediaPlayer2.mpd/tracklist", nil)
			req.SetPathValue("player", "org.mpris.MediaPlayer2.mpd")
			w := httptest.NewRecorder()

			handler(w, req)

			if w.Code != tt.wantStatusCode {
				t.Errorf("status = %d, want %d", w.Code, tt.wantStatusCode)
			}
			if !strings.Contains(w.Body.String(), tt.wantBodyMatch) {
				t.Errorf("body = %q, want to contain %q", w.Body.String(), tt.wantBodyMatch)
			}
		})
	}
}

func TestWithTrackRoutePattern(t *testing.T) {
	newMux := func(gotBus, gotTrack *string) *http.ServeMux {
		mux := http.NewServeMux()
		mux.HandleFunc("POST /players/{player}/tracklist/goto/{trackid}",
			withTrack(func(w http.ResponseWriter, r *http.Request, busName, trackRef string) {
				*gotBus, *gotTrack = busName, trackRef
				w.WriteHeader(http.StatusAccepted)
			}))
		return mux
	}

	t.Run("last segment", func(t *testing.T) {
		var gotBus, gotTrack string
		req := httptest.NewRequest("POST", "/players/org.mpris.MediaPlayer2.mpd/tracklist/goto/7", nil)
		w := httptest.NewRecorder()
		newMux(&gotBus, &gotTrack).ServeHTTP(w, req)

		if w.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
		}
		if gotBus != "org.mpris.MediaPlayer2.mpd" {
			t.Errorf("busName = %q, want %q", gotBus, "org.mpris.MediaPlayer2.mpd")
		}
		if gotTrack != "7" {
			t.Errorf("trackRef = %q, want %q", gotTrack, "7")
		}
	})

	t.Run("percent-encoded full object path", func(t *testing.T) {
		var gotBus, gotTrack string
		req := httptest.NewRequest("POST",
			"/players/org.mpris.MediaPlayer2.mpd/tracklist/goto/%2Forg%2Fmpris%2FMediaPlayer2%2FTrack%2F7", nil)
		w := httptest.NewRecorder()
		newMux(&gotBus, &gotTrack).ServeHTTP(w, req)

		if w.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusAccepted)
		}
		if gotTrack != "/org/mpris/MediaPlayer2/Track/7" {
			t.Errorf("trackRef = %q, want %q", gotTrack, "/org/mpris/MediaPlayer2/Track/7")
		}
	})
}

// TestWithPlayer tests the middleware for extracting busName
func TestWithPlayer(t *testing.T) {
	tests := []struct {
		name      string
		busName   string
		wantCalls int
	}{
		{
			name:      "valid busName is passed to next handler",
			busName:   "org.mpris.MediaPlayer2.spotify",
			wantCalls: 1,
		},
		{
			name:      "empty busName is passed to next handler",
			busName:   "",
			wantCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var receivedBusName string

			nextFunc := func(w http.ResponseWriter, r *http.Request, busName string) {
				calls++
				receivedBusName = busName
				w.WriteHeader(http.StatusOK)
			}

			handler := withPlayer(nextFunc)

			req := httptest.NewRequest("POST", "/players/"+tt.busName+"/play", nil)
			req.SetPathValue("player", tt.busName)
			w := httptest.NewRecorder()

			handler(w, req)

			if calls != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls, tt.wantCalls)
			}

			if receivedBusName != tt.busName {
				t.Errorf("busName = %q, want %q", receivedBusName, tt.busName)
			}
		})
	}
}

func TestWithPlayerAction(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "applied", want: http.StatusAccepted},
		{name: "player not found", err: &mpris.PlayerNotFoundError{BusName: "org.mpris.MediaPlayer2.mpd"}, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			handler := withPlayerAction(func(busName string) error {
				got = append(got, busName)
				return tt.err
			})

			req := httptest.NewRequest("POST", "/players/org.mpris.MediaPlayer2.mpd/play", nil)
			req.SetPathValue("player", "org.mpris.MediaPlayer2.mpd")
			w := httptest.NewRecorder()

			handler(w, req)

			if want := []string{"org.mpris.MediaPlayer2.mpd"}; !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %q, want %q", got, want)
			}
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestWithTrackAction(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "applied", want: http.StatusAccepted},
		{name: "tracklist unsupported", err: &mpris.TracklistUnsupportedError{BusName: "org.mpris.MediaPlayer2.mpd"}, want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got [][2]string
			handler := withTrackAction(func(busName, trackRef string) error {
				got = append(got, [2]string{busName, trackRef})
				return tt.err
			})

			req := httptest.NewRequest("POST", "/players/org.mpris.MediaPlayer2.mpd/tracklist/goto/7", nil)
			req.SetPathValue("player", "org.mpris.MediaPlayer2.mpd")
			req.SetPathValue("trackid", "7")
			w := httptest.NewRecorder()

			handler(w, req)

			if want := [][2]string{{"org.mpris.MediaPlayer2.mpd", "7"}}; !reflect.DeepEqual(got, want) {
				t.Errorf("calls = %q, want %q", got, want)
			}
			if w.Code != tt.want {
				t.Errorf("status = %d, want %d", w.Code, tt.want)
			}
		})
	}
}

func TestPlayerBodyHandlers(t *testing.T) {
	const busName = "org.mpris.MediaPlayer2.mpd"

	handlers := []struct {
		name       string
		newHandler func(record func(args ...any) error) http.HandlerFunc
		body       string
		wantArgs   []any
	}{
		{
			name: "seek",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SeekHandler(func(busName string, offset int64) error {
					return record(busName, offset)
				})
			},
			body:     `{"offset":-5000000}`,
			wantArgs: []any{busName, int64(-5000000)},
		},
		{
			name: "position",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetPositionHandler(func(busName, trackID string, position int64) error {
					return record(busName, trackID, position)
				})
			},
			body:     `{"track_id":"/org/mpris/MediaPlayer2/Track/7","position":42000000}`,
			wantArgs: []any{busName, "/org/mpris/MediaPlayer2/Track/7", int64(42000000)},
		},
		{
			name: "volume",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetVolumeHandler(func(busName string, volume float64) error {
					return record(busName, volume)
				})
			},
			body:     `{"volume":0.35}`,
			wantArgs: []any{busName, 0.35},
		},
		{
			name: "loop",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetLoopHandler(func(busName string, status mpris.LoopStatus) error {
					return record(busName, status)
				})
			},
			body:     `{"loop":"Playlist"}`,
			wantArgs: []any{busName, mpris.LoopPlaylist},
		},
		{
			name: "shuffle",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return SetShuffleHandler(func(busName string, shuffle bool) error {
					return record(busName, shuffle)
				})
			},
			body:     `{"shuffle":true}`,
			wantArgs: []any{busName, true},
		},
		{
			name: "add track",
			newHandler: func(record func(args ...any) error) http.HandlerFunc {
				return AddTrackHandler(func(busName, uri, afterTrack string, setAsCurrent bool) error {
					return record(busName, uri, afterTrack, setAsCurrent)
				})
			},
			body:     `{"uri":"file:///music/a.flac","after_track":"/org/mpris/MediaPlayer2/Track/7","set_as_current":true}`,
			wantArgs: []any{busName, "file:///music/a.flac", "/org/mpris/MediaPlayer2/Track/7", true},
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
			{name: "valid body", body: h.body, wantCode: http.StatusAccepted, wantCalls: [][]any{h.wantArgs}},
			{name: "player not found", body: h.body, err: &mpris.PlayerNotFoundError{BusName: busName}, wantCode: http.StatusNotFound, wantCalls: [][]any{h.wantArgs}},
			{name: "invalid JSON", body: `{`, wantCode: http.StatusBadRequest},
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
				req.SetPathValue("player", busName)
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
