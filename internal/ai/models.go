package ai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Choice is one value a setting can take.
type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Option is a setting some models have besides reasoning effort, such as speed.
type Option struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Values  []Choice `json:"values"`
	Default string   `json:"default"`
}

// Model is what an assistant says it can run. An empty ID leaves the choice to
// the assistant.
type Model struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Older         bool     `json:"older,omitempty"`
	Efforts       []Choice `json:"efforts"`
	DefaultEffort string   `json:"default_effort,omitempty"`
	Options       []Option `json:"options"`
}

// Models asks the chosen assistant what it offers. Nothing is sent to a model,
// so it costs nothing.
func Models(ctx context.Context, set Settings, store *Store) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	switch set.Provider {
	case "claude":
		return claudeModels(ctx)
	case "grok":
		return grokModels(ctx)
	case "openai":
		if set.BaseURL == "" {
			return nil, errors.New("set the endpoint URL first")
		}
		key, err := store.Key(set)
		if err != nil {
			return nil, err
		}
		return openAIModels(ctx, set.BaseURL, key)
	}
	return nil, errors.New("unknown AI provider")
}

// ask writes one request to a command line assistant and reads its output until
// answer accepts a line.
func ask(ctx context.Context, cmd *exec.Cmd, request any, answer func([]byte) bool) error {
	b, err := json.Marshal(request)
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		_ = in.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	if _, err := in.Write(append(b, '\n')); err != nil {
		return err
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64*1024), 4<<20)
	for scan.Scan() {
		if answer(scan.Bytes()) {
			return nil
		}
	}
	if ctx.Err() != nil {
		return errors.New("it took too long to list its models")
	}
	return errors.New("it did not list its models; check that it is signed in")
}

func claudeModels(ctx context.Context) ([]Model, error) {
	bin, err := findCommand("claude")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "vantage-ai-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cmd := exec.CommandContext(ctx, bin, "-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands", "--no-session-persistence")
	cmd.Dir = dir
	cmd.Env = claudeEnv()
	var models []Model
	err = ask(ctx, cmd, map[string]any{"type": "control_request", "request_id": "1", "request": map[string]any{"subtype": "initialize"}},
		func(line []byte) bool {
			models = parseClaudeModels(line)
			return len(models) > 0
		})
	return models, err
}

var effortNames = map[string]string{"low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra high", "max": "Max"}

func efforts(ids ...string) []Choice {
	out := []Choice{}
	for _, id := range ids {
		name := effortNames[id]
		if name == "" {
			name = id
		}
		out = append(out, Choice{id, name})
	}
	return out
}

func parseClaudeModels(line []byte) []Model {
	var m struct {
		Type     string `json:"type"`
		Response struct {
			Response struct {
				Models []struct {
					Value       string   `json:"value"`
					DisplayName string   `json:"displayName"`
					Description string   `json:"description"`
					Overflow    bool     `json:"overflow"`
					Efforts     []string `json:"supportedEffortLevels"`
					Fast        bool     `json:"supportsFastMode"`
				} `json:"models"`
			} `json:"response"`
		} `json:"response"`
	}
	if json.Unmarshal(line, &m) != nil || m.Type != "control_response" {
		return nil
	}
	var out []Model
	for _, c := range m.Response.Response.Models {
		model := Model{ID: c.Value, Name: c.DisplayName, Description: c.Description, Older: c.Overflow, Efforts: efforts(c.Efforts...), Options: []Option{}}
		if c.Value == "default" {
			model.ID = ""
		}
		if c.Fast {
			model.Options = append(model.Options, Option{ID: "fast", Name: "Speed", Default: "false",
				Values: []Choice{{"false", "Standard"}, {"true", "Fast (costs more)"}}})
		}
		out = append(out, model)
	}
	return out
}

func grokModels(ctx context.Context) ([]Model, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("Grok is not supported on Windows yet")
	}
	bin, err := findCommand("grok")
	if err != nil {
		return nil, err
	}
	home, err := newGrokHome("")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home.dir)
	// An account with only one model may never send the notice.
	ctx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	// Without --no-leader it goes through a shared background process, which
	// with a fresh home only knows one model.
	cmd := exec.CommandContext(ctx, bin, "agent", "--no-leader", "stdio")
	cmd.Dir, cmd.Env = home.work, home.env
	// It answers at once with only what it has to hand, which in a fresh home is
	// next to nothing, then sends the account's list in a notice.
	var first, models []Model
	err = ask(ctx, cmd, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}},
		func(line []byte) bool {
			list, complete := parseGrokModels(line)
			if complete {
				models = list
			} else if len(list) > 0 {
				first = list
			}
			return complete
		})
	if err != nil && len(first) > 0 {
		return first, nil
	}
	return models, err
}

type grokState struct {
	Current string `json:"currentModelId"`
	Models  []struct {
		ID          string `json:"modelId"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Meta        struct {
			Efforts []struct {
				Value   string `json:"value"`
				Label   string `json:"label"`
				Default bool   `json:"default"`
			} `json:"reasoningEfforts"`
			Options []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Current string `json:"currentValue"`
				Values  []struct {
					Value string `json:"value"`
					Name  string `json:"name"`
				} `json:"values"`
			} `json:"modelOptions"`
		} `json:"_meta"`
	} `json:"availableModels"`
}

// parseGrokModels reads either message, and says whether it was the full list.
func parseGrokModels(line []byte) ([]Model, bool) {
	var m struct {
		Method string    `json:"method"`
		Params grokState `json:"params"`
		Result struct {
			Meta struct {
				State grokState `json:"modelState"`
			} `json:"_meta"`
		} `json:"result"`
	}
	if json.Unmarshal(line, &m) != nil {
		return nil, false
	}
	state, complete := m.Result.Meta.State, false
	if m.Method == "_x.ai/models/update" {
		state, complete = m.Params, true
	}
	var out []Model
	for _, g := range state.Models {
		model := Model{ID: g.ID, Name: g.Name, Description: g.Description, Efforts: []Choice{}, Options: []Option{}}
		for _, e := range g.Meta.Efforts {
			model.Efforts = append(model.Efforts, Choice{e.Value, e.Label})
			if e.Default {
				model.DefaultEffort = e.Value
			}
		}
		for _, o := range g.Meta.Options {
			option := Option{ID: o.ID, Name: o.Name, Default: o.Current}
			for _, v := range o.Values {
				option.Values = append(option.Values, Choice{v.Value, v.Name})
			}
			model.Options = append(model.Options, option)
		}
		out = append(out, model)
	}
	// Choosing nothing runs whichever Grok itself is set to.
	if i := slices.IndexFunc(out, func(m Model) bool { return m.ID == state.Current }); i >= 0 {
		own := out[i]
		own.ID, own.Name, own.Options = "", "Default ("+own.Name+")", []Option{}
		out = slices.Insert(out, 0, own)
	}
	return out, complete && len(out) > 0
}

func openAIModels(ctx context.Context, base, key string) ([]Model, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := noRedirects.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the endpoint answered %s", res.Status)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&body); err != nil {
		return nil, errors.New("the endpoint did not send a list of models")
	}
	var out []Model
	for _, d := range body.Data {
		if modelName.MatchString(d.ID) {
			// The API does not say which models reason, so all are offered it.
			out = append(out, Model{ID: d.ID, Name: d.ID, Efforts: efforts("low", "medium", "high"), Options: []Option{}})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the endpoint lists no models")
	}
	slices.SortFunc(out, func(a, b Model) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
