package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDesktopUploadCORS(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	cases := []struct {
		mode, path, origin string
		allowed            bool
	}{
		{"desktop", "/api/sftp/c1/upload", "wails://wails", true},
		{"desktop", "/api/shared/h1/upload", "http://wails.localhost", true},
		{"desktop", "/api/sftp/c1/upload", "https://example.com", false},
		{"desktop", "/api/sftp/c1/remove", "wails://wails", false},
		{"server", "/api/sftp/c1/upload", "wails://wails", false},
	}
	for _, c := range cases {
		s := &Server{d: Deps{Mode: c.mode}}
		req := httptest.NewRequest(http.MethodOptions, c.path, nil)
		req.Header.Set("Origin", c.origin)
		rec := httptest.NewRecorder()
		s.desktopUploadCORS(next).ServeHTTP(rec, req)
		got := rec.Header().Get("Access-Control-Allow-Origin")
		if c.allowed && (rec.Code != http.StatusNoContent || got != c.origin) {
			t.Errorf("%+v: code %d origin %q", c, rec.Code, got)
		}
		if !c.allowed && (rec.Code != http.StatusTeapot || got != "") {
			t.Errorf("%+v: code %d origin %q", c, rec.Code, got)
		}
	}
}
