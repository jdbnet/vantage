package httpapi

import (
	"net/http"
	"strings"

	"github.com/jdbnet/vantage/internal/sshx"
)

// tunnelSession finds the live session a tunnel request is about. Tunnels
// listen on the machine running this process, so they are only offered by the
// desktop app, where that is the user's own computer.
func (s *Server) tunnelSession(w http.ResponseWriter, r *http.Request) (*sshx.Session, bool) {
	if s.d.Mode != "desktop" {
		writeErr(w, http.StatusForbidden, "tunnels are only available in the desktop app")
		return nil, false
	}
	sess := s.d.Conns.Get(r.PathValue("cid"))
	if sess == nil {
		writeErr(w, http.StatusNotFound, "unknown connection")
		return nil, false
	}
	return sess, true
}

func (s *Server) handleListTunnels(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.tunnelSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sess.Tunnels()})
}

func (s *Server) handleOpenTunnel(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.tunnelSession(w, r)
	if !ok {
		return
	}
	var body struct {
		Host string `json:"host"`
		Port int    `json:"port"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	host := strings.TrimSpace(body.Host)
	if host == "" {
		host = "localhost"
	}
	if len(host) > 253 || strings.ContainsAny(host, " /\\\r\n\t") {
		writeErr(w, http.StatusBadRequest, "invalid host")
		return
	}
	if body.Port < 1 || body.Port > 65535 {
		writeErr(w, http.StatusBadRequest, "port must be between 1 and 65535")
		return
	}
	info, listening, err := sess.OpenTunnel(r.Context(), host, body.Port)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tunnel": info, "listening": listening})
}

func (s *Server) handleCloseTunnel(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.tunnelSession(w, r)
	if !ok {
		return
	}
	if !sess.CloseTunnel(r.PathValue("id")) {
		writeErr(w, http.StatusNotFound, "unknown tunnel")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
