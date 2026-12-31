package vaults

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoopbackGuard(t *testing.T) {
	g := LoopbackGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	cases := []struct {
		method, host, origin string
		want                 int
	}{
		{"POST", "127.0.0.1:7688", "", 200},
		{"POST", "127.0.0.1:7688", "wails://wails", 200},
		{"POST", "127.0.0.1:7688", "http://wails.localhost", 200},
		{"POST", "127.0.0.1:7688", "https://example.com", 403},
		{"POST", "127.0.0.1:7688", "null", 403},
		{"POST", "127.0.0.1:7688", "http://127.0.0.1:7688", 200},
		{"POST", "127.0.0.1:7688", "http://127.0.0.1:54321", 403},
		{"POST", "127.0.0.1:7688", "http://localhost:3000", 403},
		{"GET", "rebound.example:7688", "", 403},
		{"GET", "localhost:7688", "https://example.com", 200},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, "/api/vaults/switch", nil)
		req.Host = c.host
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("%+v: %d", c, rec.Code)
		}
	}
}
