package ui

import "os"

const adminPrefix = "/ui/admin"

// AdminLink is where the dashboard's admin icon points. Proxied means URL is
// served by this app through the admin socket, so it opens in the same tab.
type AdminLink struct {
	URL     string
	Proxied bool
}

// adminLink prefers the proxy while the socket exists; with systemd socket
// activation it does before the app itself is started.
func (h *Handler) adminLink() AdminLink {
	if h.adminSocket != "" {
		if _, err := os.Stat(h.adminSocket); err == nil {
			return AdminLink{URL: adminPrefix + "/", Proxied: true}
		}
	}
	return AdminLink{URL: h.admin}
}
