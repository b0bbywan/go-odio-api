package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/b0bbywan/go-odio-api/backend/bluetooth"
	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
	"github.com/b0bbywan/go-odio-api/logger"
)

func AudioHandler(pa *pulseaudio.PulseAudioBackend, bt *bluetooth.BluetoothBackend) http.HandlerFunc {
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
			multi, err := pa.GetMultiOutput()
			if err != nil {
				return nil, err
			}
			enrichMultiOutput(multi, deviceNames(bt))
			resp["multi_output"] = multi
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

	var validErr *pulseaudio.ValidationError
	if errors.As(err, &validErr) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	http.Error(w, err.Error(), http.StatusInternalServerError)
}

func MuteClientHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withSink(pa, func(w http.ResponseWriter, r *http.Request, sink string) {
		handleAudioError(w, pa.ToggleMute(sink))
	})
}

func MuteMasterHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleAudioError(w, pa.ToggleMuteMaster())
	}
}

func SetVolumeClientHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withSink(pa, func(w http.ResponseWriter, r *http.Request, sink string) {
		withBody(validateVolume, func(w http.ResponseWriter, r *http.Request, req *setVolumeRequest) {
			handleAudioError(w, pa.SetVolume(sink, req.Volume))
		})(w, r)
	})
}

func SetVolumeMasterHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withBody(validateVolume, func(w http.ResponseWriter, r *http.Request, req *setVolumeRequest) {
		handleAudioError(w, pa.SetVolumeMaster(req.Volume))
	})
}

func SetDefaultOutputHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withOutput(pa, func(w http.ResponseWriter, r *http.Request, output string) {
		handleAudioError(w, pa.SetDefaultOutput(output))
	})
}

func MuteOutputHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withOutput(pa, func(w http.ResponseWriter, r *http.Request, output string) {
		handleAudioError(w, pa.ToggleMuteOutput(output))
	})
}

func SetVolumeOutputHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withOutput(pa, func(w http.ResponseWriter, r *http.Request, output string) {
		withBody(validateVolume, func(w http.ResponseWriter, r *http.Request, req *setVolumeRequest) {
			handleAudioError(w, pa.SetVolumeOutput(output, req.Volume))
		})(w, r)
	})
}

func withOutput(
	pa *pulseaudio.PulseAudioBackend,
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

// multiOutputDelayRequest is the delay an output joins or moves to, in
// milliseconds; Enable treats an absent body as no added delay.
type multiOutputDelayRequest struct {
	DelayMs *int `json:"delay_ms"`
}

func (q *multiOutputDelayRequest) delay() int {
	if q.DelayMs == nil {
		return 0
	}
	return *q.DelayMs
}

// MultiOutputEnableHandler checks the output into the group, optionally with
// the delay from the body.
func MultiOutputEnableHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withOutput(pa, func(w http.ResponseWriter, r *http.Request, output string) {
		if r.ContentLength == 0 {
			handleAudioError(w, pa.EnableMultiOutput(output, 0))
			return
		}
		withBody(func(req *multiOutputDelayRequest) error { return nil },
			func(w http.ResponseWriter, r *http.Request, req *multiOutputDelayRequest) {
				handleAudioError(w, pa.EnableMultiOutput(output, req.delay()))
			})(w, r)
	})
}

// MultiOutputDelayHandler moves a checked output's delay.
func MultiOutputDelayHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return withOutput(pa, func(w http.ResponseWriter, r *http.Request, output string) {
		withBody(func(req *multiOutputDelayRequest) error { return nil },
			func(w http.ResponseWriter, r *http.Request, req *multiOutputDelayRequest) {
				handleAudioError(w, pa.SetMultiOutputDelay(output, req.delay()))
			})(w, r)
	})
}

func CookieHandler(pa *pulseaudio.PulseAudioBackend) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := pa.Cookie()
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
	pa *pulseaudio.PulseAudioBackend,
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
