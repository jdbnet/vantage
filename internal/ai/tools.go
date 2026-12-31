package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/jdbnet/vantage/internal/idgen"
)

// Tool describes one thing the assistant can do, in the form both MCP and
// OpenAI-compatible APIs take.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
}

func schema(required []string, props map[string]any) map[string]any {
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

func prop(kind, desc string) map[string]any {
	return map[string]any{"type": kind, "description": desc}
}

var toolList = []Tool{
	{"run_command", "Run a shell command on the server and return its output and exit code. The user may have to approve it.", schema([]string{"command", "why"}, map[string]any{
		"command":         prop("string", "A POSIX sh command."),
		"why":             prop("string", "One short sentence telling the user why."),
		"timeout_seconds": prop("integer", "Up to 600. The default is 120."),
	})},
	{"read_file", "Read a text file on the server.", schema([]string{"path"}, map[string]any{
		"path": prop("string", "Absolute path."),
		"why":  prop("string", "One short sentence telling the user why."),
	})},
	{"write_file", "Replace a text file on the server with new contents, or create it. An existing file is backed up first. The user may have to approve it.", schema([]string{"path", "content", "why"}, map[string]any{
		"path":    prop("string", "Absolute path."),
		"content": prop("string", "The complete new contents."),
		"why":     prop("string", "One short sentence telling the user why."),
	})},
}

// Toolbox is what a provider may call.
type Toolbox interface {
	Call(name string, args json.RawMessage) (result string, isError bool)
}

// tools checks, asks about and carries out what the assistant wants to do.
type tools struct {
	chat     *Chat
	ctx      context.Context
	provider string
	before   func()
}

func (t *tools) Call(name string, raw json.RawMessage) (string, bool) {
	c := t.chat
	c.acting.Lock()
	defer c.acting.Unlock()
	if t.ctx.Err() != nil {
		return "The user stopped the assistant.", true
	}
	var args struct {
		Command string `json:"command"`
		Path    string `json:"path"`
		Content string `json:"content"`
		Why     string `json:"why"`
		Timeout int    `json:"timeout_seconds"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return "The arguments are not valid JSON.", true
	}
	it := Item{Kind: "tool", Tool: name, Why: Redact(args.Why), Status: "pending"}
	var verdict Verdict
	switch name {
	case "run_command":
		if strings.TrimSpace(args.Command) == "" || strings.ContainsRune(args.Command, 0) {
			return "command is required", true
		}
		it.Command = args.Command
		verdict = Classify(args.Command)
		t.checkOverwrites(&verdict)
	case "read_file", "write_file":
		p, err := cleanPath(args.Path)
		if err != nil {
			return err.Error(), true
		}
		it.Path = p
		real, err := c.target.Resolve(p)
		if err != nil {
			return "Cannot check the path: " + err.Error(), true
		}
		if real != p {
			verdict.raise(Change, "is a link to "+real)
		}
		if secretPath(p) || secretPath(real) {
			verdict.raise(Dangerous, "touches a file that holds secrets")
		}
		if name == "write_file" {
			if len(args.Content) > maxFile {
				return "The new contents are too large.", true
			}
			verdict.raise(Change, "changes a file")
			if protectedWrite(p) || protectedWrite(real) {
				verdict.raise(Dangerous, "a mistake here can lock you out or stop the server booting")
			}
			before, err := c.target.ReadFile(p)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "Cannot read the current file, so it will not be replaced: " + err.Error(), true
			}
			// What was read had secrets masked, so writing it back would
			// replace the real ones with the mask.
			if containsMask(args.Content) && !containsMask(before) {
				return "Not written: the new contents hold a mask such as [removed], which stands for a real value you were not shown. Writing it would destroy that value. Change only the lines you need with a command such as sed, and leave the secret lines alone.", true
			}
			it.Before, it.After = before, args.Content
		}
	default:
		return "There is no tool called " + name + ".", true
	}
	it.Level, it.Reasons = verdict.Level.String(), verdict.Reasons
	t.before()
	command, ok, reason := t.approve(&it, verdict)
	if !ok {
		c.log(t.provider, it, "rejected")
		msg := "The user rejected this. Do not try to get the same effect another way."
		if reason != "" {
			msg += " They said: " + reason
		}
		return msg, true
	}
	edited := ""
	if name == "run_command" && command != it.Command {
		edited = "The user changed the command before approving it. What ran was: " + command + "\n"
		it.Command = command
	}
	out, failed := t.run(&it, args.Timeout)
	c.log(t.provider, it, it.Approval)
	return edited + out, failed
}

// checkOverwrites looks on the server for anything the command would replace.
func (t *tools) checkOverwrites(v *Verdict) {
	if v.Level >= Dangerous {
		return
	}
	for _, o := range v.Overwrites {
		dest := o.dest.text
		// A backup under a name made as it runs is the usual careful step.
		backup := strings.Contains(dest, ".bak") || strings.Contains(dest, ".orig")
		if !o.dest.known && backup {
			continue
		}
		relative := !strings.HasPrefix(dest, "/")
		if !o.dest.known || o.dest.glob || relative && v.Moves || strings.HasPrefix(dest, "~") && !strings.HasPrefix(dest, "~/") {
			v.raise(Dangerous, "may overwrite a file, and which cannot be checked")
			return
		}
		dir, full, err := t.chat.target.Stat(dest)
		targets := []string{}
		if err == nil && dir {
			// Copying into a folder replaces files of the same name.
			for _, s := range o.sources {
				targets = append(targets, path.Join(dest, path.Base(s)))
			}
		}
		for _, p := range targets {
			_, exists, statErr := t.chat.target.Stat(p)
			full, err = full || exists, errors.Join(err, statErr)
		}
		switch {
		case err != nil:
			v.raise(Dangerous, "may overwrite a file, and it cannot be checked")
		case full:
			v.raise(Dangerous, "replaces what is already in "+dest)
		}
	}
}

// approve waits for the user when the mode does not allow the action by itself.
func (t *tools) approve(it *Item, verdict Verdict) (command string, ok bool, reason string) {
	c := t.chat
	c.mu.Lock()
	mode, havePassword := c.mode, c.sudo != ""
	c.mu.Unlock()

	needsPassword := it.Tool == "run_command" && !havePassword && t.sudoNeedsPassword(it.Command)
	auto := verdict.Level < Dangerous && (mode == ModeYOLO || mode == ModeRead && verdict.Level == ReadOnly) && !needsPassword
	it.NeedsSudo = needsPassword
	if auto {
		it.Approval, it.Status = "auto", "running"
		it.ID = c.add(*it)
		return it.Command, true, ""
	}

	// The wait is registered before the UI hears of the request.
	ch := make(chan Decision, 1)
	it.ID = c.addPending(*it, ch)
	defer func() {
		c.mu.Lock()
		delete(c.pending, it.ID)
		c.mu.Unlock()
	}()
	select {
	case d := <-ch:
		if !d.Approve {
			it.Status, it.Approval = "rejected", "rejected"
			c.update(it.ID, func(x *Item) { x.Status, x.Approval, x.NeedsSudo = it.Status, it.Approval, false })
			return "", false, Redact(d.Reason)
		}
		if d.Sudo != "" {
			c.mu.Lock()
			c.sudo = d.Sudo
			c.mu.Unlock()
		}
		command = it.Command
		if it.Tool == "run_command" && strings.TrimSpace(d.Command) != "" {
			command = d.Command
		}
		it.Approval = "you"
		c.update(it.ID, func(x *Item) {
			x.Status, x.Approval, x.Command, x.NeedsSudo = "running", "you", command, false
		})
		return command, true, ""
	case <-t.ctx.Done():
		it.Status, it.Approval = "rejected", "rejected"
		c.update(it.ID, func(x *Item) { x.Status, x.NeedsSudo = "rejected", false })
		return "", false, "stopped"
	}
}

func (c *Chat) addPending(it Item, ch chan Decision) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	it.ID = idgen.New()
	c.items = append(c.items, it)
	c.pending[it.ID] = ch
	c.emit(Event{Type: "item", Item: &it, Running: true})
	return it.ID
}

func usesSudo(command string) bool {
	for _, f := range strings.FieldsFunc(command, func(r rune) bool { return strings.ContainsRune(" \t\n;|&()`", r) }) {
		if f == "sudo" {
			return true
		}
	}
	return false
}

func (t *tools) sudoNeedsPassword(command string) bool {
	if !usesSudo(command) {
		return false
	}
	ctx, cancel := context.WithTimeout(t.ctx, sudoCheckWithin)
	defer cancel()
	_, exit, err := t.chat.target.Run(ctx, "sudo -n true 2>/dev/null </dev/null\n")
	return err == nil && exit != 0
}

func (t *tools) run(it *Item, seconds int) (string, bool) {
	c := t.chat
	c.mu.Lock()
	password := c.sudo
	c.mu.Unlock()

	var out string
	var failed bool
	var exit *int
	switch it.Tool {
	case "read_file":
		text, err := c.target.ReadFile(it.Path)
		if err != nil {
			out, failed = err.Error(), true
		} else {
			out = text
		}
	case "write_file":
		backup, err := c.target.WriteFile(it.Path, it.After)
		switch {
		case err != nil:
			out, failed = err.Error(), true
		case backup != "":
			out = "Written. The old file is at " + backup
		default:
			out = "Created."
		}
	default:
		timeout := defaultTimeout
		if seconds > 0 {
			timeout = min(time.Duration(seconds)*time.Second, longestTimeout)
		}
		ctx, cancel := context.WithTimeout(t.ctx, timeout)
		defer cancel()
		script := wrapScript(it.Command)
		if password != "" && usesSudo(it.Command) {
			script = sudoScript(it.Command, password)
		}
		text, code, err := c.target.Run(ctx, script)
		out, exit = text, &code
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			out += fmt.Sprintf("\nStopped after %s.", timeout)
			failed = true
		case errors.Is(err, context.Canceled):
			out += "\nStopped by the user."
			failed = true
		case err != nil:
			out += "\n" + err.Error()
			failed = true
		case code != 0:
			failed = true
			if password != "" && strings.Contains(text, sudoRefused) {
				c.mu.Lock()
				c.sudo = ""
				c.mu.Unlock()
			}
		}
	}
	out = Redact(out, password)
	status := "done"
	if failed {
		status = "failed"
	}
	*it = c.update(it.ID, func(x *Item) {
		x.Status, x.Output, x.Exit = status, out, exit
		// The diff has been seen; only the outcome is worth keeping.
		x.Before, x.After = Redact(x.Before, password), Redact(x.After, password)
		x.Command = Redact(x.Command, password)
	})
	if exit != nil {
		return fmt.Sprintf("exit code %d\n%s", *exit, out), failed
	}
	return out, failed
}

func (c *Chat) log(provider string, it Item, approval string) {
	detail := it.Command
	if it.Tool != "run_command" {
		detail = it.Tool + " " + it.Path
	}
	_ = c.store.Log(Record{Time: time.Now(), Host: c.host, Provider: provider, Kind: it.Tool, Detail: Redact(detail), Approval: approval, Exit: it.Exit})
}
