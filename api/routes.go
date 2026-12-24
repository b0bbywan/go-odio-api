package api

import (
	"net/http"
	"strings"

	"github.com/b0bbywan/go-odio-api/backend"
	"github.com/b0bbywan/go-odio-api/backend/bluetooth"
	"github.com/b0bbywan/go-odio-api/backend/login1"
	"github.com/b0bbywan/go-odio-api/backend/mpris"
	"github.com/b0bbywan/go-odio-api/backend/pulseaudio"
	"github.com/b0bbywan/go-odio-api/backend/systemd"
	"github.com/b0bbywan/go-odio-api/logger"
	"github.com/b0bbywan/go-odio-api/proxy"
	"github.com/b0bbywan/go-odio-api/ui"
)

func (s *Server) registerServerRoutes(b *backend.Backend) {
	s.mux.HandleFunc(
		"/server",
		JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return b.GetServerDeviceInfo()
		}),
	)

	// SSE event stream
	if s.sse {
		s.mux.HandleFunc("GET /events", sseHandler(s.broadcaster))
		logger.Info("[api] SSE route registered at /events")
	}
}

func (s *Server) registerUIRoutes() {
	uiHandler := ui.NewHandler(s.config.Port, s.broadcaster, s.config.UI.Admin, s.config.UI.AdminSocket)
	uiHandler.RegisterRoutes(s.mux)
	logger.Info("[api] UI routes registered at /ui")
}

func (s *Server) registerBluetoothRoutes(b *bluetooth.BluetoothBackend) {
	s.mux.HandleFunc(
		"GET /bluetooth",
		JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return b.GetStatus(), nil
		}),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/power_up",
		withBluetoothAction(b.PowerUp),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/power_down",
		withBluetoothAction(b.PowerDown),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/pairing_mode",
		withBluetoothAction(b.NewPairing),
	)
	s.mux.HandleFunc(
		"GET /bluetooth/devices",
		JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return b.GetDevices(), nil
		}),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/scan",
		withBluetoothAction(b.StartScan),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/scan/stop",
		withBluetoothAction(b.StopScan),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/connect",
		withBluetoothAddress(b.Connect),
	)
	s.mux.HandleFunc(
		"POST /bluetooth/disconnect",
		withBluetoothAddress(b.Disconnect),
	)
}

func (s *Server) registerLogin1Routes(b *login1.Login1Backend) {
	s.mux.HandleFunc(
		"/power",
		JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return b.Status(), nil
		}),
	)
	s.mux.HandleFunc(
		"POST /power/reboot",
		withLogin1(b.Reboot),
	)
	s.mux.HandleFunc(
		"POST /power/power_off",
		withLogin1(b.PowerOff),
	)
}

func (s *Server) registerPulseRoutes(b *pulseaudio.PulseAudioBackend, bt *bluetooth.BluetoothBackend) {
	s.mux.HandleFunc(
		"GET /audio",
		AudioHandler(b, bt),
	)
	s.mux.HandleFunc(
		"GET /audio/cookie",
		CookieHandler(b),
	)
	s.mux.HandleFunc(
		"/audio/server",
		JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
			return b.ServerInfo()
		}),
	)
	s.mux.HandleFunc(
		"POST /audio/server/mute",
		MuteMasterHandler(b),
	)
	s.mux.HandleFunc(
		"POST /audio/server/volume",
		SetVolumeMasterHandler(b),
	)
	s.mux.HandleFunc(
		"/audio/clients",
		listHandler(b.ListClients, b.CacheUpdatedAt),
	)
	s.mux.HandleFunc(
		"POST /audio/clients/{sink}/mute",
		MuteClientHandler(b),
	)
	s.mux.HandleFunc(
		"POST /audio/clients/{sink}/volume",
		SetVolumeClientHandler(b),
	)
	s.mux.HandleFunc(
		"/audio/outputs",
		listHandler(b.ListOutputs, b.OutputCacheUpdatedAt),
	)
	s.mux.HandleFunc(
		"POST /audio/outputs/{output}/default",
		SetDefaultOutputHandler(b),
	)
	s.mux.HandleFunc(
		"POST /audio/outputs/{output}/mute",
		MuteOutputHandler(b),
	)
	s.mux.HandleFunc(
		"POST /audio/outputs/{output}/volume",
		SetVolumeOutputHandler(b),
	)
	if b.ProcessingEnabled() {
		s.mux.HandleFunc(
			"/audio/processing",
			listHandler(b.ListProcessing, b.ProcessingUpdatedAt),
		)
		s.mux.HandleFunc(
			"POST /audio/processing/{feature}/enable",
			withProcessing(b.EnableProcessing),
		)
		s.mux.HandleFunc(
			"POST /audio/processing/{feature}/disable",
			withProcessing(b.DisableProcessing),
		)
		// The Multi Output group: always there, membership by output.
		s.mux.HandleFunc(
			"GET /audio/multi_output",
			JSONHandler(func(w http.ResponseWriter, r *http.Request) (any, error) {
				multi, err := b.GetMultiOutput()
				if err != nil {
					return nil, err
				}
				enrichMultiOutput(multi, deviceNames(bt))
				return multi, nil
			}),
		)
		s.mux.HandleFunc(
			"POST /audio/multi_output/{output}/enable",
			MultiOutputEnableHandler(b),
		)
		s.mux.HandleFunc(
			"POST /audio/multi_output/{output}/disable",
			withOutput(b, func(w http.ResponseWriter, r *http.Request, output string) {
				handleAudioError(w, b.DisableMultiOutput(output))
			}),
		)
		s.mux.HandleFunc(
			"POST /audio/multi_output/{output}/delay",
			MultiOutputDelayHandler(b),
		)
	}
}

func (s *Server) registerSystemdRoutes(b *systemd.SystemdBackend) {
	s.mux.HandleFunc(
		"/services",
		listHandler(b.PublicServices, b.CacheUpdatedAt),
	)
	s.mux.HandleFunc(
		"POST /services/{scope}/{unit}/enable",
		withService(b, b.EnableService),
	)
	s.mux.HandleFunc(
		"POST /services/{scope}/{unit}/disable",
		withService(b, b.DisableService),
	)
	s.mux.HandleFunc(
		"POST /services/{scope}/{unit}/start",
		withService(b, b.StartService),
	)
	s.mux.HandleFunc(
		"POST /services/{scope}/{unit}/stop",
		withService(b, b.StopService),
	)
	s.mux.HandleFunc(
		"POST /services/{scope}/{unit}/restart",
		withService(b, b.RestartService),
	)
	for _, svc := range b.ProxiedServices() {
		s.mux.Handle(svc.URL, proxy.New(strings.TrimSuffix(svc.URL, "/"), svc.Proxy))
		logger.Info("[api] %s proxied at %s", svc.Name, svc.URL)
	}
}

func (s *Server) registerMPRISRoutes(b *mpris.MPRISBackend) {
	s.mux.HandleFunc(
		"/players",
		listHandler(b.ListPlayers, b.CacheUpdatedAt),
	)
	s.mux.HandleFunc(
		"GET /players/{player}/cover",
		CoverHandler(b.GetPlayerFromCache),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/play",
		PlayHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/pause",
		PauseHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/play_pause",
		PlayPauseHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/stop",
		StopHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/next",
		NextHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/previous",
		PreviousHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/seek",
		SeekHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/position",
		SetPositionHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/volume",
		SetVolumeHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/loop",
		SetLoopHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/shuffle",
		SetShuffleHandler(b),
	)
	s.mux.HandleFunc(
		"GET /players/{player}/tracklist",
		TracklistHandler(b.GetTracklist),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/tracklist/goto/{trackid}",
		GoToHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/tracklist/add",
		AddTrackHandler(b),
	)
	s.mux.HandleFunc(
		"POST /players/{player}/tracklist/remove/{trackid}",
		RemoveTrackHandler(b),
	)
}
