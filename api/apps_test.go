package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/b0bbywan/go-odio-api/backend"
	"github.com/b0bbywan/go-odio-api/backend/systemd"
	"github.com/b0bbywan/go-odio-api/config"
)

func appServer(t *testing.T, services ...config.SystemdService) *Server {
	t.Helper()
	b, err := systemd.New(context.Background(), &config.SystemdConfig{Enabled: true, UserServices: services}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewServer(&config.ApiConfig{Enabled: true}, &backend.Backend{Systemd: b})
}

func TestApps_ProxiedToSocket(t *testing.T) {
	// t.TempDir can exceed sun_path's 108 bytes.
	dir, err := os.MkdirTemp("", "odio")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "app.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 1)
	app := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Method + " " + r.URL.Path + " " + r.Header.Get("X-Forwarded-Prefix")
		w.WriteHeader(http.StatusAccepted)
	})}
	go func() { _ = app.Serve(ln) }()
	t.Cleanup(func() { _ = app.Close() })

	s := appServer(t, config.SystemdService{Name: "a.service", URL: "/apps/a/", Socket: socket})
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("PUT", "/apps/a/player/webradios/1", nil))

	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want the app's 202", rec.Code)
	}
	if g := <-got; g != "PUT /player/webradios/1 /apps/a" {
		t.Errorf("app got %q", g)
	}
}

func TestApps_Status(t *testing.T) {
	s := appServer(t,
		config.SystemdService{Name: "down.service", URL: "/apps/down/", Socket: "/nonexistent/app.sock"},
		config.SystemdService{Name: "link.service", URL: "/apps/link/"},
	)
	tests := []struct {
		path string
		want int
	}{
		{"/apps/down/", http.StatusBadGateway},
		{"/apps/link/", http.StatusNotFound},
		{"/apps/unknown/", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, httptest.NewRequest("GET", tt.path, nil))
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}
