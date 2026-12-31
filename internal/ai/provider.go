package ai

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Request is one turn. With no Tools the model can only write text.
type Request struct {
	System string
	Prompt string
	Tools  Toolbox
}

// Provider runs a turn, passing text to emit as it arrives.
type Provider interface {
	Run(ctx context.Context, req Request, emit func(string)) error
}

var providerNames = map[string]string{
	"claude": "Claude Code",
	"grok":   "Grok / Cursor",
	"openai": "OpenAI-compatible endpoint",
}

// ProviderInfo is what the settings screen shows.
type ProviderInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Available bool     `json:"available"`
	Models    []string `json:"models"`
}

// Providers lists the assistants and whether each can be used on this machine.
func Providers() []ProviderInfo {
	_, claude := findCommand("claude")
	_, grok := findCommand("grok")
	// Grok Build's Unix launcher is all this has been checked against.
	grokOK := grok == nil && runtime.GOOS != "windows"
	return []ProviderInfo{
		{ID: "claude", Name: providerNames["claude"], Available: claude == nil, Models: []string{"opus", "sonnet", "haiku"}},
		{ID: "grok", Name: providerNames["grok"], Available: grokOK, Models: []string{"default", "composer-2.5", "grok-4.7"}},
		{ID: "openai", Name: providerNames["openai"], Available: true, Models: []string{}},
	}
}

// findCommand looks on PATH and in the usual per-user folder, which a desktop
// launcher often leaves off PATH.
func findCommand(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return filepath.Abs(p)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"} {
		if p, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s is not installed", name)
}

// NewProvider builds the chosen assistant.
func NewProvider(set Settings, store *Store) (Provider, error) {
	model := set.Models[set.Provider]
	switch set.Provider {
	case "claude":
		bin, err := findCommand("claude")
		if err != nil {
			return nil, err
		}
		return claude{bin: bin, model: model}, nil
	case "grok":
		if runtime.GOOS == "windows" {
			return nil, errors.New("Grok is not supported on Windows yet")
		}
		bin, err := findCommand("grok")
		if err != nil {
			return nil, err
		}
		return grok{bin: bin, model: model}, nil
	case "openai":
		if set.BaseURL == "" || model == "" {
			return nil, errors.New("set the endpoint URL and model in the assistant settings")
		}
		key, err := store.Key(set)
		if err != nil {
			return nil, err
		}
		return openAI{base: set.BaseURL, model: model, key: key}, nil
	}
	return nil, errors.New("unknown AI provider")
}

const turnLimit = 30 * time.Minute

// errEscaped stops a turn in which the model reached for a tool that is not
// ours. The restrictions should prevent it; this is the backstop.
func errEscaped(tool string) error {
	return fmt.Errorf("stopped: the assistant tried to use %q, which is not a Vantage tool", tool)
}

// runCLI feeds a command line assistant its input and hands each output line to
// line, which can end the run by returning an error.
func runCLI(ctx context.Context, cmd *exec.Cmd, cancel context.CancelFunc, line func([]byte) error) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr capped
	cmd.Stderr = &stderr
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	var fail error
	r := bufio.NewReaderSize(stdout, 64*1024)
	for {
		b, err := r.ReadBytes('\n')
		if len(b) > 0 && fail == nil {
			if fail = line(b); fail != nil {
				cancel()
			}
		}
		if err != nil {
			if err != io.EOF && fail == nil {
				fail = err
			}
			break
		}
	}
	err = cmd.Wait()
	switch {
	case fail != nil:
		return fail
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\nError: "); i >= 0 {
			msg = msg[i+1:]
		}
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// cleanEnv passes a command line assistant only what it needs to run and sign
// in, not the rest of Vantage's environment.
func cleanEnv(keep []string, set ...string) []string {
	keep = append(keep, "PATH", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR", "TEMP", "TMP", "SystemRoot", "APPDATA", "LOCALAPPDATA", "USERPROFILE",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSL_CERT_FILE", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS")
	env := slices.Clone(set)
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}
