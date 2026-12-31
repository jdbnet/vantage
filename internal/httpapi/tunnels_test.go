package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jdbnet/vantage/internal/sshx"
)

func TestTunnelsDesktopOnly(t *testing.T) {
	for mode, want := range map[string]int{"server": http.StatusForbidden, "desktop": http.StatusNotFound} {
		s := &Server{d: Deps{Mode: mode, Conns: sshx.NewRegistry()}}
		rec := httptest.NewRecorder()
		s.handleListTunnels(rec, httptest.NewRequest(http.MethodGet, "/api/tunnels/x", nil))
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", mode, rec.Code, want)
		}
	}
}
