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

func TestUnix_Location(t *testing.T) {
	tests := []struct {
		name, location, want string
	}{
		{"root path", "/login?next=%2Fa#top", "/apps/test/login?next=%2Fa#top"},
		{"escaped path", "/a%2Fb", "/apps/test/a%2Fb"},
		{"already prefixed", "/apps/test/login", "/apps/test/login"},
		{"lookalike prefix", "/apps/testing", "/apps/test/apps/testing"},
		{"the app's own host", "http://localhost/login", "/apps/test/login"},
		{"relative", "login", "login"},
		{"another site", "https://example.com/login", "https://example.com/login"},
		{"another site, no scheme", "//example.com/login", "//example.com/login"},
		{"none", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			socket := unixApp(t, func(w http.ResponseWriter, r *http.Request) {
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}
				w.WriteHeader(http.StatusFound)
			})
			rec := httptest.NewRecorder()
			Unix("/apps/test", socket).ServeHTTP(rec, httptest.NewRequest("GET", "/apps/test/", nil))
			if got := rec.Header().Get("Location"); got != tt.want {
				t.Errorf("Location = %q, want %q", got, tt.want)
			}
		})
	}
}
