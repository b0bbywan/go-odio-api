package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/b0bbywan/go-odio-api/backend/mpris"
)

// withPlayer extracts the busName and calls next
func withPlayer(
	next func(w http.ResponseWriter, r *http.Request, busName string),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		busName := r.PathValue("player")
		next(w, r, busName)
	}
}

// handleMPRISError handles MPRIS errors and returns the appropriate HTTP response
func handleMPRISError(w http.ResponseWriter, err error) {
	if err == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	// Handle invalid busName errors
	var invalidBusNameErr *mpris.InvalidBusNameError
	if errors.As(err, &invalidBusNameErr) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Handle validation errors
	var validErr *mpris.ValidationError
	if errors.As(err, &validErr) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Handle player not found errors
	var notFoundErr *mpris.PlayerNotFoundError
	if errors.As(err, &notFoundErr) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Tracklist unsupported: the resource doesn't exist for this player
	var unsupportedErr *mpris.TracklistUnsupportedError
	if errors.As(err, &unsupportedErr) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	// Handle capability errors
	var capErr *mpris.CapabilityError
	if errors.As(err, &capErr) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func withPlayerAction(action func(busName string) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		handleMPRISError(w, action(busName))
	})
}

// Handlers for actions with body
func SeekHandler(seek func(busName string, offset int64) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *mpris.SeekRequest) {
			handleMPRISError(w, seek(busName, req.Offset))
		})(w, r)
	})
}

func SetPositionHandler(setPosition func(busName, trackID string, position int64) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *mpris.PositionRequest) {
			handleMPRISError(w, setPosition(busName, req.TrackID, req.Position))
		})(w, r)
	})
}

func SetVolumeHandler(setVolume func(busName string, volume float64) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *mpris.VolumeRequest) {
			handleMPRISError(w, setVolume(busName, req.Volume))
		})(w, r)
	})
}

func SetLoopHandler(setLoop func(busName string, status mpris.LoopStatus) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *mpris.LoopRequest) {
			handleMPRISError(w, setLoop(busName, mpris.LoopStatus(req.Loop)))
		})(w, r)
	})
}

func SetShuffleHandler(setShuffle func(busName string, shuffle bool) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *mpris.ShuffleRequest) {
			handleMPRISError(w, setShuffle(busName, req.Shuffle))
		})(w, r)
	})
}

// withTrack extracts the {trackid} parameter: the last segment of a track's
// object path (or the %2F-encoded full path), resolved against the cached
// tracklist by the backend.
func withTrack(
	next func(w http.ResponseWriter, r *http.Request, busName, trackRef string),
) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		next(w, r, busName, r.PathValue("trackid"))
	})
}

func withTrackAction(action func(busName, trackRef string) error) http.HandlerFunc {
	return withTrack(func(w http.ResponseWriter, r *http.Request, busName, trackRef string) {
		handleMPRISError(w, action(busName, trackRef))
	})
}

func TracklistHandler(getTracklist func(string) (*mpris.TracklistResponse, error)) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		resp, err := getTracklist(busName)
		if err != nil {
			handleMPRISError(w, err)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
}

func AddTrackHandler(addTrack func(busName, uri, afterTrack string, setAsCurrent bool) error) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		withBody(nil, func(w http.ResponseWriter, r *http.Request, req *mpris.AddTrackRequest) {
			handleMPRISError(w, addTrack(busName, req.Uri, req.AfterTrack, req.SetAsCurrent))
		})(w, r)
	})
}

func CoverHandler(getPlayer func(string) (*mpris.Player, error)) http.HandlerFunc {
	return withPlayer(func(w http.ResponseWriter, r *http.Request, busName string) {
		player, err := getPlayer(busName)
		if err != nil {
			handleMPRISError(w, err)
			return
		}

		artUrl := player.Metadata["mpris:artUrl"]
		switch {
		case artUrl == "":
			http.NotFound(w, r)
		case strings.HasPrefix(artUrl, "file://"):
			// Standards-compliant MPRIS daemons percent-encode reserved
			// characters in file:// URIs (RFC 3986). Parse to recover the
			// decoded filesystem path.
			u, err := url.Parse(artUrl)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			http.ServeFile(w, r, u.Path)
		case strings.HasPrefix(artUrl, "http://"), strings.HasPrefix(artUrl, "https://"):
			http.Redirect(w, r, artUrl, http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	})
}
