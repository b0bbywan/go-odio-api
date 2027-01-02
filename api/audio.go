package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
	"github.com/b0bbywan/go-odio-api/logger"
)

func AudioHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
		clients, err := pa.ListClients()
		if err != nil {
			return nil, err
		}
		outputs, err := pa.ListOutputs()
		if err != nil {
			return nil, err
		}
		resp := map[string]any{
			"kind":    pa.Kind(),
			"clients": clients,
			"outputs": outputs,
		}
		if pa.ProcessingEnabled() {
			processing, err := pa.ListProcessing()
			if err != nil {
				return nil, err
			}
			resp["processing"] = processing
		}
		setCacheHeader(w, audioUpdatedAt(pa))
		return resp, nil
	})
}

// audioUpdatedAt is the latest update of the caches GET /audio serves.
func audioUpdatedAt(pa *pulseaudio.PulseAudioBackend) time.Time {
	updated := pa.CacheUpdatedAt()
	for _, t := range []time.Time{pa.OutputCacheUpdatedAt(), pa.ProcessingUpdatedAt()} {
		if t.After(updated) {
			updated = t
		}
	}
	return updated
}

func handleAudioError(w http.ResponseWriter, err error) {
	if err == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	var disabledErr *pulseaudio.DisabledError
	if errors.As(err, &disabledErr) {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	var notFoundErr *pulseaudio.NotFoundError
	if errors.As(err, &notFoundErr) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	var notReadyErr *pulseaudio.NotReadyError
	if errors.As(err, &notReadyErr) {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func withSinkAction(action func(sink string) error) http.HandlerFunc {
	return withSink(func(w http.ResponseWriter, r *http.Request, sink string) {
		handleAudioError(w, action(sink))
	})
}

func MuteMasterHandler(toggleMute func() error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleAudioError(w, toggleMute())
	}
}

func SetVolumeClientHandler(setVolume func(sink string, volume float32) error) http.HandlerFunc {
	return withSink(func(w http.ResponseWriter, r *http.Request, sink string) {
		withBody(validateVolume, func(w http.ResponseWriter, r *http.Request, req *setVolumeRequest) {
			handleAudioError(w, setVolume(sink, req.Volume))
		})(w, r)
	})
}

func SetVolumeMasterHandler(setVolume func(volume float32) error) http.HandlerFunc {
	return withBody(validateVolume, func(w http.ResponseWriter, r *http.Request, req *setVolumeRequest) {
		handleAudioError(w, setVolume(req.Volume))
	})
}

func withOutputAction(action func(output string) error) http.HandlerFunc {
	return withOutput(func(w http.ResponseWriter, r *http.Request, output string) {
		handleAudioError(w, action(output))
	})
}

func SetVolumeOutputHandler(setVolume func(output string, volume float32) error) http.HandlerFunc {
	return withOutput(func(w http.ResponseWriter, r *http.Request, output string) {
		withBody(validateVolume, func(w http.ResponseWriter, r *http.Request, req *setVolumeRequest) {
			handleAudioError(w, setVolume(output, req.Volume))
		})(w, r)
	})
}

func withOutput(
	fn func(w http.ResponseWriter, r *http.Request, output string),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		output := r.PathValue("output")
		if output == "" {
			http.Error(w, "missing output", http.StatusNotFound)
			return
		}
		fn(w, r, output)
	}
}

func withProcessing(action func(feature string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleAudioError(w, action(r.PathValue("feature")))
	}
}

func CookieHandler(cookie func() ([]byte, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := cookie()
		if err != nil {
			handleAudioError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="cookie"`)
		if _, err := w.Write(data); err != nil {
			logger.Warn("[api] failed to write cookie response: %v", err)
		}
	}
}

func withSink(
	fn func(w http.ResponseWriter, r *http.Request, sink string),
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sink := r.PathValue("sink")
		if sink == "" {
			http.Error(w, "missing sink", http.StatusNotFound)
			return
		}

		fn(w, r, sink)
	}
}
