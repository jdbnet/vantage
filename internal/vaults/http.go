package vaults

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/jdbnet/vantage/internal/auth"
)

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/vaults" || strings.HasPrefix(r.URL.Path, "/api/vaults/") {
		m.routeVault(w, r)
		return
	}
	m.mu.Lock()
	core := m.core
	closed := m.closed
	m.mu.Unlock()
	if closed || core == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	core.Handler().ServeHTTP(w, r)
}

func (m *Manager) routeVault(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/vaults":
		m.handleList(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/vaults":
		m.handleCreate(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/vaults/switch":
		m.handleSwitch(w, r)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/vaults/"):
		m.handleRename(w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/vaults/"):
		m.handleRemove(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (m *Manager) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"vaults": m.List()})
}

func (m *Manager) handleCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	res, err := m.Add(body.Name)
	m.finish(w, res, err)
}

func (m *Manager) handleSwitch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	res, err := m.Switch(strings.TrimSpace(body.ID))
	m.finish(w, res, err)
}

func (m *Manager) handleRename(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	res, err := m.Rename(vaultID(r), body.Name)
	m.finish(w, res, err)
}

func (m *Manager) handleRemove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeleteFiles bool `json:"delete_files"`
	}
	if err := readOptionalJSON(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	res, err := m.Remove(vaultID(r), body.DeleteFiles)
	m.finish(w, res, err)
}

func (m *Manager) finish(w http.ResponseWriter, res Result, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	if res.Switched {
		clearSession(w)
	}
	writeJSON(w, http.StatusOK, res)
}

func vaultID(r *http.Request) string {
	id := strings.TrimPrefix(r.URL.Path, "/api/vaults/")
	id = strings.Trim(id, "/")
	return id
}

func clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, ErrNotFound) {
		status = http.StatusNotFound
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return errors.New("invalid json")
	}
	return nil
}

func readOptionalJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	err := json.NewDecoder(r.Body).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	return errors.New("invalid json")
}
