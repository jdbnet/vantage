package vaults

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"github.com/jdbnet/vantage/internal/appcore"
	"github.com/jdbnet/vantage/internal/idgen"
)

const (
	DefaultID   = "default"
	DefaultName = "Default"
	ListenAddr  = "127.0.0.1:7688"
	configName  = "vaults.json"
	maxName     = 64
)

var (
	ErrNotFound  = errors.New("vault not found")
	ErrLastVault = errors.New("cannot remove the last vault")
	ErrDuplicate = errors.New("a vault with that name already exists")
	ErrName      = errors.New("name required")
	ErrInvalid   = errors.New("invalid name")
)

type Vault struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Info struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

type Result struct {
	OK         bool   `json:"ok"`
	Vault      Info   `json:"vault"`
	Vaults     []Info `json:"vaults"`
	NeedsSetup bool   `json:"needs_setup"`
	Accent     string `json:"accent_color"`
	Switched   bool   `json:"switched"`
}

type fileConfig struct {
	Active string  `json:"active"`
	Vaults []Vault `json:"vaults"`
}

type Manager struct {
	mu     sync.Mutex
	home   string
	listen string
	cfg    fileConfig
	core   *appcore.Core
	closed bool
}

func Open(home string) (*Manager, error) {
	return OpenListen(home, ListenAddr)
}

func OpenListen(home, listen string) (*Manager, error) {
	if listen == "" {
		listen = ListenAddr
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	cfg, err := loadOrCreate(home)
	if err != nil {
		return nil, err
	}
	m := &Manager{home: home, listen: listen, cfg: cfg}
	if err := m.openActive(); err != nil {
		return nil, err
	}
	m.core.StartSyncClient()
	return m, nil
}

func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closeLocked()
}

func (m *Manager) closeLocked() error {
	if m.closed {
		return nil
	}
	m.closed = true
	if m.core == nil {
		return nil
	}
	core := m.core
	m.core = nil
	return core.Close()
}

func (m *Manager) DataDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.core != nil {
		return m.core.DataDir
	}
	return m.home
}

func (m *Manager) Listen() string {
	if m.listen == "" {
		return ListenAddr
	}
	return m.listen
}

func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.infosLocked()
}

func (m *Manager) Add(name string) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Result{}, errors.New("closed")
	}
	name, err := cleanName(name, m.cfg.Vaults, "")
	if err != nil {
		return Result{}, err
	}
	id := idgen.New()
	m.cfg.Vaults = append(m.cfg.Vaults, Vault{ID: id, Name: name})
	if err := save(m.home, m.cfg); err != nil {
		m.cfg.Vaults = without(m.cfg.Vaults, id)
		return Result{}, err
	}
	res, err := m.switchLocked(id)
	if err != nil {
		m.cfg.Vaults = without(m.cfg.Vaults, id)
		_ = save(m.home, m.cfg)
		_ = os.RemoveAll(filepath.Join(m.home, "vaults", id))
		return Result{}, err
	}
	return res, nil
}

func (m *Manager) Switch(id string) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.switchLocked(id)
}

func (m *Manager) Rename(id, name string) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Result{}, errors.New("closed")
	}
	idx := -1
	for i, v := range m.cfg.Vaults {
		if v.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Result{}, ErrNotFound
	}
	name, err := cleanName(name, m.cfg.Vaults, id)
	if err != nil {
		return Result{}, err
	}
	prev := m.cfg.Vaults[idx].Name
	m.cfg.Vaults[idx].Name = name
	if err := save(m.home, m.cfg); err != nil {
		m.cfg.Vaults[idx].Name = prev
		return Result{}, err
	}
	return m.snapshotLocked(false)
}

func (m *Manager) Remove(id string, deleteFiles bool) (Result, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Result{}, errors.New("closed")
	}
	if len(m.cfg.Vaults) <= 1 {
		return Result{}, ErrLastVault
	}
	if _, ok := m.lookup(id); !ok {
		return Result{}, ErrNotFound
	}
	switched := false
	if m.cfg.Active == id {
		fallback := fallbackID(m.cfg.Vaults, id)
		if _, err := m.switchLocked(fallback); err != nil {
			return Result{}, err
		}
		switched = true
	}
	kept := append([]Vault(nil), m.cfg.Vaults...)
	m.cfg.Vaults = without(m.cfg.Vaults, id)
	if err := save(m.home, m.cfg); err != nil {
		m.cfg.Vaults = kept
		return Result{}, err
	}
	if deleteFiles {
		if err := deleteVaultFiles(m.home, id); err != nil {
			return Result{}, err
		}
	}
	return m.snapshotLocked(switched)
}

func (m *Manager) switchLocked(id string) (Result, error) {
	if m.closed {
		return Result{}, errors.New("closed")
	}
	if _, ok := m.lookup(id); !ok {
		return Result{}, ErrNotFound
	}
	if m.cfg.Active == id && m.core != nil {
		return m.snapshotLocked(false)
	}
	prevID := m.cfg.Active
	if m.core != nil {
		prev := m.core
		m.core = nil
		if err := prev.Close(); err != nil {
			return Result{}, m.restore(prevID, err)
		}
	}
	m.cfg.Active = id
	if err := m.openActive(); err != nil {
		return Result{}, m.restore(prevID, err)
	}
	if err := save(m.home, m.cfg); err != nil {
		_ = m.core.Close()
		m.core = nil
		return Result{}, m.restore(prevID, err)
	}
	m.core.StartSyncClient()
	return m.snapshotLocked(true)
}

func (m *Manager) restore(id string, cause error) error {
	m.cfg.Active = id
	if err := m.openActive(); err != nil {
		return fmt.Errorf("%w (restore %s: %v)", cause, id, err)
	}
	m.core.StartSyncClient()
	return cause
}

func (m *Manager) openActive() error {
	dir, err := m.dir(m.cfg.Active)
	if err != nil {
		return err
	}
	core, err := appcore.Open(dir, "desktop", m.Listen(), false)
	if err != nil {
		return err
	}
	m.core = core
	return nil
}

func (m *Manager) dir(id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("invalid vault id")
	}
	if id == DefaultID {
		return m.home, nil
	}
	return filepath.Join(m.home, "vaults", id), nil
}

func (m *Manager) lookup(id string) (Vault, bool) {
	for _, v := range m.cfg.Vaults {
		if v.ID == id {
			return v, true
		}
	}
	return Vault{}, false
}

func (m *Manager) infosLocked() []Info {
	out := make([]Info, 0, len(m.cfg.Vaults))
	for _, v := range m.cfg.Vaults {
		out = append(out, Info{ID: v.ID, Name: v.Name, Active: v.ID == m.cfg.Active})
	}
	return out
}

func (m *Manager) snapshotLocked(switched bool) (Result, error) {
	if m.core == nil {
		return Result{}, errors.New("no active vault")
	}
	st, err := m.core.Store.LoadSettings()
	if err != nil {
		return Result{}, err
	}
	var active Info
	infos := m.infosLocked()
	for _, info := range infos {
		if info.Active {
			active = info
			break
		}
	}
	return Result{
		OK:         true,
		Vault:      active,
		Vaults:     infos,
		NeedsSetup: m.core.NeedsSetup(),
		Accent:     st.AccentColor,
		Switched:   switched,
	}, nil
}

func fallbackID(vaults []Vault, removing string) string {
	for _, v := range vaults {
		if v.ID != removing && v.ID == DefaultID {
			return v.ID
		}
	}
	for _, v := range vaults {
		if v.ID != removing {
			return v.ID
		}
	}
	return ""
}

func without(vaults []Vault, id string) []Vault {
	out := make([]Vault, 0, len(vaults))
	for _, v := range vaults {
		if v.ID != id {
			out = append(out, v)
		}
	}
	return out
}

func loadOrCreate(home string) (fileConfig, error) {
	path := filepath.Join(home, configName)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := fileConfig{
			Active: DefaultID,
			Vaults: []Vault{{ID: DefaultID, Name: DefaultName}},
		}
		if err := save(home, cfg); err != nil {
			return fileConfig{}, err
		}
		return cfg, nil
	}
	if err != nil {
		return fileConfig{}, err
	}
	var cfg fileConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return fileConfig{}, fmt.Errorf("vaults.json: %w", err)
	}
	if err := normalize(&cfg); err != nil {
		return fileConfig{}, err
	}
	return cfg, nil
}

func normalize(cfg *fileConfig) error {
	if len(cfg.Vaults) == 0 {
		return errors.New("vaults.json has no vaults")
	}
	seen := map[string]struct{}{}
	names := map[string]struct{}{}
	for i := range cfg.Vaults {
		cfg.Vaults[i].Name = strings.TrimSpace(cfg.Vaults[i].Name)
		id := cfg.Vaults[i].ID
		name := cfg.Vaults[i].Name
		if !validID(id) {
			return fmt.Errorf("invalid vault id %q", id)
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("duplicate vault id %q", id)
		}
		seen[id] = struct{}{}
		if name == "" {
			return errors.New("vault name required")
		}
		if _, ok := names[name]; ok {
			return fmt.Errorf("duplicate vault name %q", name)
		}
		names[name] = struct{}{}
	}
	if _, ok := seen[cfg.Active]; !ok {
		cfg.Active = cfg.Vaults[0].ID
	}
	return nil
}

func save(home string, cfg fileConfig) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(home, ".vaults-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	dest := filepath.Join(home, configName)
	if err := os.Rename(tmpName, dest); err != nil {
		if runtime.GOOS == "windows" {
			_ = os.Remove(dest)
			if err2 := os.Rename(tmpName, dest); err2 != nil {
				return err2
			}
		} else {
			return err
		}
	}
	cleanup = false
	return os.Chmod(dest, 0o600)
}

func deleteVaultFiles(home, id string) error {
	if !validID(id) {
		return errors.New("invalid vault id")
	}
	if id != DefaultID {
		return os.RemoveAll(filepath.Join(home, "vaults", id))
	}
	names := []string{
		"vantage.db",
		"vantage.db-wal",
		"vantage.db-shm",
		"vantage.db-journal",
		"session.key",
		"dek",
	}
	var first error
	for _, name := range names {
		err := os.Remove(filepath.Join(home, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	if err := os.RemoveAll(filepath.Join(home, "shared")); err != nil && first == nil {
		first = err
	}
	return first
}

func cleanName(name string, vaults []Vault, exceptID string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ErrName
	}
	if len(name) > maxName {
		return "", ErrInvalid
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return "", ErrInvalid
		}
	}
	for _, v := range vaults {
		if v.ID == exceptID {
			continue
		}
		if v.Name == name {
			return "", ErrDuplicate
		}
	}
	return name, nil
}

func validID(id string) bool {
	if id == DefaultID {
		return true
	}
	if len(id) != 26 {
		return false
	}
	for _, r := range id {
		if !unicode.IsUpper(r) && !unicode.IsDigit(r) {
			return false
		}
		switch r {
		case 'I', 'L', 'O', 'U':
			return false
		}
	}
	return true
}
