package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// claude runs Claude Code with all of its own tools, settings, skills and MCP
// servers switched off, and ours switched on.
type claude struct {
	bin, model, effort string
	fast               bool
}

func claudeEnv() []string {
	return cleanEnv([]string{"HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "AWS_PROFILE", "AWS_REGION"},
		"MCP_TOOL_TIMEOUT=86400000")
}

const mcpPrefix = "mcp__vantage__"

func (p claude) Run(ctx context.Context, req Request, emit func(string)) error {
	dir, err := os.MkdirTemp("", "vantage-ai-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	args := []string{
		"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		"--tools", "", "--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands",
		"--permission-mode", "dontAsk", "--no-session-persistence", "--system-prompt", req.System,
	}
	if p.model != "" {
		args = append(args, "--model", p.model)
	}
	if p.effort != "" {
		args = append(args, "--effort", p.effort)
	}
	if p.fast {
		args = append(args, "--settings", `{"fastMode":true}`)
	}
	if req.Tools != nil {
		srv, err := serveMCP(req.Tools)
		if err != nil {
			return err
		}
		defer srv.Close()
		cfg, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"vantage": map[string]any{
			"type": "http", "url": srv.URL, "headers": map[string]string{"Authorization": "Bearer " + srv.Token},
		}}})
		if err != nil {
			return err
		}
		// A file keeps the token off the command line.
		file := filepath.Join(dir, "mcp.json")
		if err := os.WriteFile(file, cfg, 0o600); err != nil {
			return err
		}
		args = append(args, "--mcp-config", file, "--allowedTools", mcpPrefix+"*")
	}

	ctx, cancel := context.WithTimeout(ctx, turnLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.bin, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(req.Prompt)
	cmd.Env = claudeEnv()

	written := false
	return runCLI(ctx, cmd, cancel, func(b []byte) error {
		return claudeLine(b, func(s string) { written = written || s != ""; emit(s) }, &written)
	})
}

func claudeLine(b []byte, emit func(string), written *bool) error {
	var m struct {
		Type    string `json:"type"`
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
		Event   struct {
			Type         string `json:"type"`
			ContentBlock struct {
				Type string `json:"type"`
				Name string `json:"name"`
			} `json:"content_block"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		} `json:"event"`
	}
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	switch {
	case m.Type == "stream_event" && m.Event.Type == "content_block_start":
		switch block := m.Event.ContentBlock; {
		case block.Type == "tool_use" && !strings.HasPrefix(block.Name, mcpPrefix):
			return errEscaped(block.Name)
		case block.Type == "text" && *written:
			emit("\n\n")
		}
	case m.Type == "stream_event" && m.Event.Delta.Type == "text_delta":
		emit(m.Event.Delta.Text)
	case m.Type == "result" && m.IsError:
		if m.Result == "" {
			m.Result = "Claude Code reported an error"
		}
		return errors.New(m.Result)
	}
	return nil
}
