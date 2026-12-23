package proxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
)

// New serves the app at target, a Unix socket or an http://host:port, under
// prefix, which has no trailing slash. The app is expected to use relative URLs
// or to root them at X-Forwarded-Prefix.
func New(prefix, target string) http.Handler {
	network, addr, host := "unix", target, "localhost"
	if hostport, ok := strings.CutPrefix(target, "http://"); ok {
		network, addr, host = "tcp", hostport, hostport
	}
	var dialer net.Dialer
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = host
			pr.Out.Host = host
			pr.SetXForwarded()
			// Set, not add: Rewrite keeps a client's own X-Forwarded-Prefix.
			pr.Out.Header.Set("X-Forwarded-Prefix", prefix)
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, addr)
			},
		},
		// api.cors.origins decides; a second Allow-Origin makes browsers reject the response.
		ModifyResponse: func(resp *http.Response) error {
			for k := range resp.Header {
				if strings.HasPrefix(k, "Access-Control-") {
					resp.Header.Del(k)
				}
			}
			prefixLocation(resp, prefix)
			return nil
		},
	}
	return http.StripPrefix(prefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isCleanPath(r.URL.Path) {
			http.Error(w, "Bad path", http.StatusBadRequest)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
}

// prefixLocation keeps under prefix the redirects of an app that ignores
// X-Forwarded-Prefix.
func prefixLocation(resp *http.Response, prefix string) {
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(loc.Path, "/") {
		return
	}
	if loc.Host != "" && loc.Host != resp.Request.Host {
		return
	}
	loc.Scheme, loc.Host = "", ""
	if loc.Path != prefix && !strings.HasPrefix(loc.Path, prefix+"/") {
		loc = &url.URL{Path: prefix + loc.Path, RawPath: prefix + loc.EscapedPath(), RawQuery: loc.RawQuery, Fragment: loc.Fragment}
	}
	resp.Header.Set("Location", loc.String())
}

// isCleanPath rejects what the mux lets through encoded, like %2e%2e or %2f%2f.
func isCleanPath(p string) bool {
	c := path.Clean(p)
	return strings.HasPrefix(p, "/") && (p == c || p == c+"/")
}
