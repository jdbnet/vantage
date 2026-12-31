package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// grok runs Grok Build, which also serves Cursor accounts, with a home folder
// of its own so none of the user's rules, skills, hooks or MCP servers load.
// Its built-in tools are removed, and only ours are allowed to run. Connectors
// attached to the account can still be listed; they are not allowed.
type grok struct{ bin, model string }

var grokBuiltins = "run_terminal_cmd,read_file,search_replace,write,grep,list_dir,web_search,web_fetch,task,Agent"

func (p grok) Run(ctx context.Context, req Request, emit func(string)) error {
	real, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	realGrok := os.Getenv("GROK_HOME")
	if realGrok == "" {
		realGrok = filepath.Join(real, ".grok")
	}
	dir, err := os.MkdirTemp("", "vantage-ai-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	home, work := filepath.Join(dir, "home"), filepath.Join(dir, "work")
	for _, d := range []string{filepath.Join(home, ".grok"), work} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}

	config := ""
	// Some account types replace the system prompt, so it goes with the message.
	prompt := req.System + "\n\n---\n\n" + req.Prompt
	if req.Tools != nil {
		srv, err := serveMCP(req.Tools)
		if err != nil {
			return err
		}
		defer srv.Close()
		config = fmt.Sprintf("[mcp_servers.vantage]\nurl = %q\nheaders = { \"Authorization\" = %q }\ntool_timeout_sec = 86400\n", srv.URL, "Bearer "+srv.Token)
		prompt = req.System + "\n\nCall the tools through use_tool as vantage__run_command, vantage__read_file and vantage__write_file.\n\n---\n\n" + req.Prompt
	}
	promptFile := filepath.Join(dir, "prompt.txt")
	if err := os.WriteFile(filepath.Join(home, ".grok", "config.toml"), []byte(config), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(promptFile, []byte(prompt), 0o600); err != nil {
		return err
	}

	args := []string{
		"--prompt-file", promptFile, "--output-format", "streaming-json",
		"--tools", "search_tool,use_tool", "--disallowed-tools", grokBuiltins,
		"--permission-mode", "dontAsk", "--no-memory", "--no-subagents", "--disable-web-search",
	}
	for _, rule := range []string{"Bash", "Edit", "Write", "Read", "Grep", "WebFetch"} {
		args = append(args, "--deny", rule)
	}
	if req.Tools != nil {
		args = append(args, "--allow", "MCPTool(vantage__*)")
	}
	if p.model != "" {
		args = append(args, "-m", p.model)
	}

	ctx, cancel := context.WithTimeout(ctx, turnLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.bin, args...)
	cmd.Dir = work
	// The sign-in is used where it is, so a renewed token is not lost.
	cmd.Env = cleanEnv([]string{"XAI_API_KEY", "CURSOR_API_KEY"},
		"HOME="+home, "GROK_HOME="+filepath.Join(home, ".grok"), "GROK_AUTH_PATH="+filepath.Join(realGrok, "auth.json"),
		"GROK_MANAGED_MCPS_ENABLED=0", "GROK_MANAGED_MCP_GATEWAY_TOOLS_ENABLED=0",
		"GROK_CURSOR_MCPS_ENABLED=0", "GROK_CLAUDE_MCPS_ENABLED=0")

	// Text after a tool call starts a new paragraph.
	written, broke := false, false
	return runCLI(ctx, cmd, cancel, func(b []byte) error {
		return grokLine(b, func(s string) {
			if broke && written {
				s = "\n\n" + strings.TrimLeft(s, "\n")
			}
			written, broke = true, false
			emit(s)
		}, &broke, req.Tools != nil)
	})
}

func grokLine(b []byte, emit func(string), broke *bool, withTools bool) error {
	var m struct {
		Type     string          `json:"type"`
		Data     json.RawMessage `json:"data"`
		Message  string          `json:"message"`
		ToolName string          `json:"toolName"`
		RawInput struct {
			ToolName string `json:"tool_name"`
		} `json:"rawInput"`
	}
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	switch m.Type {
	case "text":
		var s string
		if json.Unmarshal(m.Data, &s) == nil && s != "" {
			emit(s)
		}
	case "tool_call":
		*broke = true
		switch {
		case m.ToolName == "search_tool":
		case m.ToolName == "use_tool" && withTools && strings.HasPrefix(m.RawInput.ToolName, "vantage__"):
		case m.ToolName == "use_tool":
			return errEscaped(m.RawInput.ToolName)
		default:
			return errEscaped(m.ToolName)
		}
	case "error":
		return errors.New(m.Message)
	}
	return nil
}
