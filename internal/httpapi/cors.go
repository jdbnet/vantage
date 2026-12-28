package httpapi

import (
	"net/http"
	"net/url"
	"strings"
)

// The desktop web view sends uploads straight to the loopback API, because its
// own asset scheme does not carry file bodies reliably and reports no useful
// progress. Those requests are cross-origin.
func (s *Server) desktopUploadCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if s.d.Mode != "desktop" || !isUploadPath(r.URL.Path) || !isDesktopOrigin(origin) {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Add("Vary", "Origin")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "POST")
			h.Set("Access-Control-Allow-Headers", "Authorization, X-Vantage-Session")
			h.Set("Access-Control-Allow-Private-Network", "true")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isUploadPath(p string) bool {
	if p == "/api/local/upload" {
		return true
	}
	for _, prefix := range []string{"/api/sftp/", "/api/shared/", "/api/remotes/"} {
		if strings.HasPrefix(p, prefix) {
			return strings.HasSuffix(p, "/upload")
		}
	}
	return false
}

func isDesktopOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "wails" || host == "wails.localhost" || strings.HasSuffix(host, ".wails.localhost")
}
