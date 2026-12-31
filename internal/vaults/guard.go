package vaults

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// LoopbackGuard protects the desktop app's local port from web pages open in a
// browser. Requests must be addressed to a loopback name, which defeats DNS
// rebinding, and a change must not come from another site.
func LoopbackGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		if !isLoopbackName(host) || (!safe && !appOrigin(r.Header.Get("Origin"), r.Host)) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackName(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// appOrigin accepts no origin (not a browser), the app's own web view, and
// pages served by this API itself. Other ports on this machine are other sites.
func appOrigin(origin, requestHost string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "wails" || host == "wails.localhost" || strings.HasSuffix(host, ".wails.localhost") || strings.EqualFold(u.Host, requestHost)
}
