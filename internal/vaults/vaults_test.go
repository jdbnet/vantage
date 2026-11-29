package vaults

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jdbnet/vantage/internal/appcore"
	"github.com/jdbnet/vantage/internal/auth"
)

func openTest(t *testing.T) (*Manager, string) {
	t.Helper()
	home := t.TempDir()
	m, err := Open(home)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, home
}

func TestOpenListen(t *testing.T) {
	m, err := OpenListen(t.TempDir(), "127.0.0.1:7689")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if m.Listen() != "127.0.0.1:7689" || m.core.Listen != "127.0.0.1:7689" {
		t.Fatalf("listen %s core %s", m.Listen(), m.core.Listen)
	}
}

func TestVaultList(t *testing.T) {
	home := t.TempDir()
	notes := filepath.Join(home, "notes.txt")
	if err := os.WriteFile(notes, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := appcore.Open(home, "desktop", ListenAddr, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Close(); err != nil {
		t.Fatal(err)
	}

	m, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })

	list := m.List()
	if len(list) != 1 || list[0].ID != DefaultID || !list[0].Active || list[0].Name != DefaultName {
		t.Fatalf("list %+v", list)
	}
	if _, err := os.Stat(filepath.Join(home, "vaults", DefaultID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("default vault moved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "vantage.db")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(notes)
	if err != nil || string(got) != "keep" {
		t.Fatalf("notes %q err %v", got, err)
	}
	info, err := os.Stat(filepath.Join(home, configName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("vaults.json mode %o", info.Mode().Perm())
	}

	res, err := m.Add("Personal")
	if err != nil {
		t.Fatal(err)
	}
	if res.Vault.ID == DefaultID || !res.Switched || res.Vault.Name != "Personal" {
		t.Fatalf("add %+v", res)
	}
	extra := filepath.Join(home, "vaults", res.Vault.ID, "vantage.db")
	if _, err := os.Stat(extra); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, res.Vault.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("extra vault created beside the home files")
	}
	if _, err := os.Stat(filepath.Join(home, "vantage.db")); err != nil {
		t.Fatal("default database moved")
	}
	if _, err := m.Add("Personal"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestVaultSwitch(t *testing.T) {
	m, _ := openTest(t)
	if err := m.core.Store.SaveSettings(map[string]string{
		"accent_color": "#112233",
		"sync_url":     "https://sync.example.invalid",
		"listen_addr":  ":9999",
	}); err != nil {
		t.Fatal(err)
	}
	old := m.core
	added, err := m.Add("Work")
	if err != nil {
		t.Fatal(err)
	}
	if m.core == old {
		t.Fatal("switch reused the core")
	}
	if m.core.Listen != ListenAddr {
		t.Fatalf("listen %s", m.core.Listen)
	}
	if _, _, err := old.Store.Meta("accent_color"); err == nil {
		t.Fatal("old core still open")
	}
	st, err := m.core.Store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if st.AccentColor != "#1ebe8a" || st.SyncURL != "" || st.GuacdAddr != "127.0.0.1:4822" {
		t.Fatalf("new vault settings %+v", st)
	}
	if !added.NeedsSetup || added.Accent != "#1ebe8a" {
		t.Fatalf("add result %+v", added)
	}

	if _, err := m.Switch(DefaultID); err != nil {
		t.Fatal(err)
	}
	st, err = m.core.Store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if st.AccentColor != "#112233" || st.SyncURL != "https://sync.example.invalid" {
		t.Fatalf("restored settings %+v", st)
	}
	if m.core.Listen != ListenAddr {
		t.Fatalf("restored listen %s", m.core.Listen)
	}

	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	status, body, _ := postJSON(t, srv.URL, "/api/setup", `{"username":"operator","password":"test-password"}`)
	if status != http.StatusOK {
		t.Fatalf("setup %d %s", status, body)
	}
	var setup struct {
		Session string `json:"session"`
	}
	if err := json.Unmarshal(body, &setup); err != nil || setup.Session == "" {
		t.Fatalf("session %q err %v", setup.Session, err)
	}
	status, body, hdr := postJSON(t, srv.URL, "/api/vaults/switch", `{"id":"`+added.Vault.ID+`"}`)
	if status != http.StatusOK {
		t.Fatalf("switch %d %s", status, body)
	}
	cookie := hdr.Get("Set-Cookie")
	if !strings.Contains(cookie, auth.CookieName+"=") || !strings.Contains(cookie, "Max-Age=0") {
		t.Fatalf("session cookie not cleared: %s", cookie)
	}
	var switched Result
	if err := json.Unmarshal(body, &switched); err != nil {
		t.Fatal(err)
	}
	if !switched.Switched || switched.Vault.ID != added.Vault.ID || switched.NeedsSetup != true {
		t.Fatalf("switch json %+v", switched)
	}
	if strings.Contains(string(body), `"session"`) {
		t.Fatalf("switch reused a session: %s", body)
	}

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+setup.Session)
	req.Header.Set("X-Vantage-Session", setup.Session)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: setup.Session})
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	meBody, _ := io.ReadAll(res.Body)
	var me struct {
		LoggedIn   bool `json:"logged_in"`
		NeedsSetup bool `json:"needs_setup"`
	}
	if err := json.Unmarshal(meBody, &me); err != nil {
		t.Fatal(err)
	}
	if me.LoggedIn || !me.NeedsSetup {
		t.Fatalf("session reused: %+v %s", me, meBody)
	}

	current := m.core
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := current.Store.Meta("accent_color"); err == nil {
		t.Fatal("quit left the active core open")
	}
}

func TestVaultRemove(t *testing.T) {
	m, home := openTest(t)
	if _, err := m.Remove(DefaultID, false); !errors.Is(err, ErrLastVault) {
		t.Fatalf("last vault: %v", err)
	}

	added, err := m.Add("Work")
	if err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(home, "vaults", added.Vault.ID)
	res, err := m.Remove(added.Vault.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Switched || res.Vault.ID != DefaultID {
		t.Fatalf("unlist %+v", res)
	}
	if _, err := os.Stat(workDir); err != nil {
		t.Fatal("unlist removed the directory")
	}

	added, err = m.Add("Work")
	if err != nil {
		t.Fatal(err)
	}
	workDir = filepath.Join(home, "vaults", added.Vault.ID)
	if _, err := m.Remove(added.Vault.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(workDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("delete files left %s: %v", workDir, err)
	}

	personal, err := m.Add("Personal")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "vantage"), []byte("bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "shared"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "shared", "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Remove(DefaultID, true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".", "vaults.json", "vantage", filepath.Join("vaults", personal.Vault.ID, "vantage.db")} {
		if _, err := os.Stat(filepath.Join(home, name)); err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
	}
	for _, name := range []string{"vantage.db", "session.key", "dek", "shared"} {
		if _, err := os.Stat(filepath.Join(home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still present: %v", name, err)
		}
	}
}

func postJSON(t *testing.T, base, path, body string) (int, []byte, http.Header) {
	t.Helper()
	res, err := http.Post(base+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, b, res.Header.Clone()
}
