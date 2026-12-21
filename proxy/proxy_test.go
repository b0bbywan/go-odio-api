package proxy

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// unixApp serves h on a Unix socket; t.TempDir can exceed sun_path's 108 bytes.
func unixApp(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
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
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return socket
}

func TestUnix_DropsAppCORSHeaders(t *testing.T) {
	socket := unixApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("X-App", "kept")
	})

	rec := httptest.NewRecorder()
	// Set by the CORS middleware before the proxy runs.
	rec.Header().Set("Access-Control-Allow-Origin", "https://pwa.odio.love")
	Unix("/apps/test", socket).ServeHTTP(rec, httptest.NewRequest("GET", "/apps/test/", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Values("Access-Control-Allow-Origin"); len(got) != 1 || got[0] != "https://pwa.odio.love" {
		t.Errorf("Access-Control-Allow-Origin = %q, want only the middleware's", got)
	}
	if got := rec.Header().Values("Access-Control-Allow-Credentials"); len(got) != 0 {
		t.Errorf("Access-Control-Allow-Credentials = %q, want it dropped", got)
	}
	if got := rec.Header().Get("X-App"); got != "kept" {
		t.Errorf("X-App = %q, want kept", got)
	}
}
