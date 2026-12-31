package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// openAI talks to any server with an OpenAI-compatible chat completions API,
// such as a local model. Vantage runs the tool loop itself.
type openAI struct{ base, model, key, effort string }

const maxSteps = 25

type chatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// noRedirects keeps the key and the conversation from being sent on elsewhere.
var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (p openAI) Run(ctx context.Context, req Request, emit func(string)) error {
	ctx, cancel := context.WithTimeout(ctx, turnLimit)
	defer cancel()
	messages := []chatMessage{{Role: "system", Content: req.System}, {Role: "user", Content: req.Prompt}}
	written := false
	for range maxSteps {
		reply, err := p.complete(ctx, messages, req.Tools != nil, func(s string) {
			if written && s != "" {
				emit("\n\n")
				written = false
			}
			emit(s)
		})
		if err != nil {
			return err
		}
		written = written || reply.Content != ""
		if len(reply.ToolCalls) == 0 || req.Tools == nil {
			return nil
		}
		messages = append(messages, reply)
		for _, call := range reply.ToolCalls {
			result, _ := req.Tools.Call(call.Function.Name, json.RawMessage(call.Function.Arguments))
			if ctx.Err() != nil {
				return ctx.Err()
			}
			messages = append(messages, chatMessage{Role: "tool", ToolCallID: call.ID, Content: result})
		}
	}
	return fmt.Errorf("stopped after %d steps; send another message to carry on", maxSteps)
}

func (p openAI) request(ctx context.Context, body any) (*http.Response, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	if p.key != "" {
		r.Header.Set("Authorization", "Bearer "+p.key)
	}
	res, err := noRedirects.Do(r)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		defer res.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 600))
		return nil, fmt.Errorf("the endpoint answered %s: %s", res.Status, strings.TrimSpace(string(msg)))
	}
	return res, nil
}

func toolDefinitions() []map[string]any {
	var out []map[string]any
	for _, t := range toolList {
		out = append(out, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Schema}})
	}
	return out
}

func (p openAI) complete(ctx context.Context, messages []chatMessage, withTools bool, emit func(string)) (chatMessage, error) {
	out := chatMessage{Role: "assistant"}
	body := map[string]any{"model": p.model, "messages": messages, "stream": true}
	if p.effort != "" {
		body["reasoning_effort"] = p.effort
	}
	if withTools {
		body["tools"] = toolDefinitions()
	}
	res, err := p.request(ctx, body)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	scan := bufio.NewScanner(res.Body)
	scan.Buffer(make([]byte, 64*1024), 4<<20)
	for scan.Scan() {
		data, ok := strings.CutPrefix(scan.Text(), "data:")
		data = strings.TrimSpace(data)
		if !ok || data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string     `json:"content"`
					ToolCalls []toolCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil {
			return out, errors.New(chunk.Error.Message)
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		if d.Content != "" {
			out.Content += d.Content
			emit(d.Content)
		}
		// Calls arrive in pieces, joined by their index.
		for _, part := range d.ToolCalls {
			if part.Index < 0 || part.Index > 31 {
				continue
			}
			for len(out.ToolCalls) <= part.Index {
				out.ToolCalls = append(out.ToolCalls, toolCall{Type: "function"})
			}
			call := &out.ToolCalls[part.Index]
			if part.ID != "" {
				call.ID = part.ID
			}
			call.Function.Name += part.Function.Name
			call.Function.Arguments += part.Function.Arguments
			if len(call.Function.Arguments) > 2*maxFile {
				return out, errors.New("the model sent a tool call that is too large")
			}
		}
	}
	for i := range out.ToolCalls {
		out.ToolCalls[i].Index = 0
		if out.ToolCalls[i].ID == "" {
			out.ToolCalls[i].ID = fmt.Sprintf("call_%d_%d", len(messages), i)
		}
	}
	return out, scan.Err()
}

type probe struct {
	called *bool
}

func (p probe) Call(string, json.RawMessage) (string, bool) { *p.called = true; return "ok", false }

// Test checks that the assistant answers and can call a tool.
func Test(ctx context.Context, set Settings, store *Store) error {
	provider, err := NewProvider(set, store)
	if err != nil {
		return err
	}
	called := false
	err = provider.Run(ctx, Request{
		System: "You are testing a connection. Do exactly what is asked.",
		Prompt: "Call the run_command tool once with the command `true` and the why `connection test`. Then reply OK.",
		Tools:  probe{&called},
	}, func(string) {})
	if err != nil {
		return err
	}
	if !called {
		return errors.New("it answered but did not call the tool; choose a model that supports tool calling")
	}
	return nil
}
