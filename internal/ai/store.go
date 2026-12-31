package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jdbnet/vantage/internal/cryptox"
)

// Settings choose the assistant. The API key is stored encrypted and never
// sent to the UI.
type Settings struct {
	Provider string            `json:"provider"`
	Models   map[string]string `json:"models"`
	// Efforts and Options hold what was chosen with each provider's model.
	Efforts map[string]string            `json:"efforts"`
	Options map[string]map[string]string `json:"options"`
	BaseURL string                       `json:"base_url"`
	APIKey  string                       `json:"api_key,omitempty"`
}

// Record is one line of the activity log.
type Record struct {
	Time     time.Time `json:"time"`
	Host     string    `json:"host"`
	Provider string    `json:"provider"`
	Kind     string    `json:"kind"`
	Detail   string    `json:"detail"`
	// Approval is who let it happen: "you", "auto" or "rejected".
	Approval string `json:"approval"`
	Exit     *int   `json:"exit,omitempty"`
}

// Store keeps settings, chats and the activity log in the data directory. None
// of it is synced.
type Store struct {
	dir string
	box func() *cryptox.Box
	mu  sync.Mutex
}

func NewStore(dataDir string, box func() *cryptox.Box) *Store {
	return &Store{dir: filepath.Join(dataDir, "ai"), box: box}
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s *Store) write(name string, data []byte) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, name+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, name))
}

func (s *Store) Settings() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings()
}

func (s *Store) settings() (Settings, error) {
	out := Settings{Provider: "claude", Models: map[string]string{}, Efforts: map[string]string{}, Options: map[string]map[string]string{}}
	b, err := os.ReadFile(filepath.Join(s.dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return out, err
	}
	if out.Models == nil {
		out.Models = map[string]string{}
	}
	if out.Efforts == nil {
		out.Efforts = map[string]string{}
	}
	if out.Options == nil {
		out.Options = map[string]map[string]string{}
	}
	return out, nil
}

// Key returns the API key in the clear, for calls to the endpoint.
func (s *Store) Key(set Settings) (string, error) {
	if set.APIKey == "" {
		return "", nil
	}
	box := s.box()
	if box == nil {
		return "", errors.New("vault is locked")
	}
	return box.Decrypt(set.APIKey)
}

// SettingsUpdate is what the UI sends. A nil APIKey keeps the stored one.
type SettingsUpdate struct {
	Provider string            `json:"provider"`
	Model    string            `json:"model"`
	Effort   string            `json:"effort"`
	Options  map[string]string `json:"options"`
	BaseURL  string            `json:"base_url"`
	APIKey   *string           `json:"api_key"`
}

// Merge applies an update without saving it. A stored key is only kept for the
// server it was saved for.
func (s *Store) Merge(u SettingsUpdate) (Settings, error) {
	set, err := s.Settings()
	if err != nil {
		return set, err
	}
	if _, ok := providerNames[u.Provider]; !ok {
		return set, fmt.Errorf("unknown AI provider")
	}
	base := strings.TrimRight(strings.TrimSpace(u.BaseURL), "/")
	if base != "" {
		parsed, err := url.Parse(base)
		if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
			return set, errors.New("the endpoint must be an http or https URL")
		}
	}
	if origin(base) != origin(set.BaseURL) {
		set.APIKey = ""
	}
	model := strings.TrimSpace(u.Model)
	if model != "" && !modelName.MatchString(model) {
		return set, errors.New("invalid model name")
	}
	effort := strings.TrimSpace(u.Effort)
	if effort != "" && !effortName.MatchString(effort) {
		return set, errors.New("invalid reasoning level")
	}
	if len(u.Options) > 8 {
		return set, errors.New("too many model options")
	}
	for k, v := range u.Options {
		if !optionName.MatchString(k) || !optionValue.MatchString(v) {
			return set, errors.New("invalid model option")
		}
	}
	set.Provider, set.BaseURL = u.Provider, base
	set.Models[u.Provider] = model
	set.Efforts[u.Provider] = effort
	set.Options[u.Provider] = u.Options
	if u.APIKey != nil {
		set.APIKey = ""
		if *u.APIKey != "" {
			box := s.box()
			if box == nil {
				return set, errors.New("vault is locked")
			}
			enc, err := box.Encrypt(*u.APIKey)
			if err != nil {
				return set, err
			}
			set.APIKey = enc
		}
	}
	return set, nil
}

// modelName keeps a model from being read as a command line option.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]=,-]{0,127}$`)

// These keep a setting from adding others to the command line.
var (
	effortName  = regexp.MustCompile(`^[a-z]{1,16}$`)
	optionName  = regexp.MustCompile(`^[a-z][A-Za-z0-9_]{0,31}$`)
	optionValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,31}$`)
)

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func (s *Store) SaveSettings(set Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return s.write("settings.json", b)
}

// History returns the saved chat for a host, or nothing for one never saved.
func (s *Store) History(hostID string) []Item {
	box := s.box()
	if box == nil || !safeID.MatchString(hostID) {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "chat-"+hostID))
	if err != nil {
		return nil
	}
	plain, err := box.Decrypt(string(b))
	if err != nil {
		return nil
	}
	var items []Item
	_ = json.Unmarshal([]byte(plain), &items)
	return items
}

const maxHistory = 200

func (s *Store) SaveHistory(hostID string, items []Item) error {
	if !safeID.MatchString(hostID) {
		return errors.New("invalid host")
	}
	if len(items) == 0 {
		return s.DeleteHistory(hostID)
	}
	box := s.box()
	if box == nil {
		return errors.New("vault is locked")
	}
	if len(items) > maxHistory {
		items = items[len(items)-maxHistory:]
	}
	b, err := json.Marshal(items)
	if err != nil {
		return err
	}
	enc, err := box.Encrypt(string(b))
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.write("chat-"+hostID, []byte(enc))
}

func (s *Store) DeleteHistory(hostID string) error {
	if !safeID.MatchString(hostID) {
		return nil
	}
	err := os.Remove(filepath.Join(s.dir, "chat-"+hostID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

const maxLog = 1 << 20

// Log appends to the activity log, keeping one older file.
func (s *Store) Log(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	name := filepath.Join(s.dir, "activity.log")
	if info, err := os.Stat(name); err == nil && info.Size() > maxLog {
		if err := os.Rename(name, name+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err == nil {
		_, err = f.Write(append(b, '\n'))
	}
	return errors.Join(err, f.Close())
}

// Activity returns the latest entries, newest first.
func (s *Store) Activity(limit int) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Record{}
	for _, name := range []string{"activity.log", "activity.log.1"} {
		b, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
			var r Record
			if json.Unmarshal([]byte(lines[i]), &r) == nil {
				out = append(out, r)
			}
		}
	}
	return out
}
