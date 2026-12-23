package proxy

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestNew_DropsAppCORSHeaders(t *testing.T) {
	socket := unixApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("X-App", "kept")
	})

	rec := httptest.NewRecorder()
	// Set by the CORS middleware before the proxy runs.
	rec.Header().Set("Access-Control-Allow-Origin", "https://pwa.odio.love")
	New("/apps/test", socket).ServeHTTP(rec, httptest.NewRequest("GET", "/apps/test/", nil))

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

func TestNew_Location(t *testing.T) {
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
			New("/apps/test", socket).ServeHTTP(rec, httptest.NewRequest("GET", "/apps/test/", nil))
			if got := rec.Header().Get("Location"); got != tt.want {
				t.Errorf("Location = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNew_LocalPort(t *testing.T) {
	got := make(chan string, 1)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Host + " " + r.URL.Path + " " + r.Header.Get("X-Forwarded-Prefix")
		w.Header().Set("Location", "http://"+r.Host+"/login")
		w.WriteHeader(http.StatusFound)
	}))
	defer app.Close()

	rec := httptest.NewRecorder()
	New("/apps/test", app.URL).ServeHTTP(rec, httptest.NewRequest("GET", "/apps/test/a", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want the app's 302", rec.Code)
	}
	if g, want := <-got, strings.TrimPrefix(app.URL, "http://")+" /a /apps/test"; g != want {
		t.Errorf("app got %q, want %q", g, want)
	}
	if got := rec.Header().Get("Location"); got != "/apps/test/login" {
		t.Errorf("Location = %q, want /apps/test/login", got)
	}
}

func TestNew_WebSocket(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/" || r.Header.Get("Upgrade") != "websocket" {
			http.Error(w, "not an upgrade", http.StatusBadRequest)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		_ = rw.Flush()
		line, _ := rw.ReadString('\n')
		_, _ = rw.WriteString("echo " + line)
		_ = rw.Flush()
	}))
	defer app.Close()
	front := httptest.NewServer(New("/apps/test", app.URL))
	defer front.Close()

	conn, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprint(conn, "GET /apps/test/ws/ HTTP/1.1\r\nHost: odio\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	_, _ = fmt.Fprint(conn, "hello\n")
	if line, err := br.ReadString('\n'); line != "echo hello\n" {
		t.Errorf("got %q (%v), want the app's echo", line, err)
	}
}
