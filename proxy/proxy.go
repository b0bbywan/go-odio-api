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

// Unix serves the app listening on socket under prefix, which has no trailing
// slash; the app is expected to root its URLs at X-Forwarded-Prefix.
func Unix(prefix, socket string) http.Handler {
	var dialer net.Dialer
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = "localhost"
			pr.Out.Host = "localhost"
			pr.SetXForwarded()
			// Set, not add: Rewrite keeps a client's own X-Forwarded-Prefix.
			pr.Out.Header.Set("X-Forwarded-Prefix", prefix)
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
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
