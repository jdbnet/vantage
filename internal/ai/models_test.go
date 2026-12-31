package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestParseClaudeModels(t *testing.T) {
	got := parseClaudeModels([]byte(`{"type":"control_response","response":{"response":{"models":[
		{"value":"default","displayName":"Default","supportedEffortLevels":["low","xhigh"]},
		{"value":"fable","displayName":"Fable","supportsFastMode":true},
		{"value":"old","displayName":"Old","overflow":true}]}}}`))
	if len(got) != 3 || got[0].ID != "" || got[0].Efforts[1].Name != "Extra high" || len(got[1].Options) != 1 || !got[2].Older {
		t.Fatalf("%+v", got)
	}
	if parseClaudeModels([]byte(`{"type":"system"}`)) != nil {
		t.Fatal("read models from another message")
	}
}

func TestParseGrokModels(t *testing.T) {
	state := `{"currentModelId":"big","availableModels":[
		{"modelId":"default","name":"Auto"},
		{"modelId":"big","name":"Big","_meta":{"reasoningEfforts":[{"value":"high","label":"High","default":true}],
		 "modelOptions":[{"id":"fast","name":"Speed","currentValue":"false","values":[{"value":"true","name":"Fast"}]}]}}]}`
	got, complete := parseGrokModels([]byte(`{"method":"_x.ai/models/update","params":` + state + `}`))
	if !complete || len(got) != 3 || got[0].ID != "" || got[0].Name != "Default (Big)" || got[0].DefaultEffort != "high" || len(got[0].Options) != 0 || len(got[2].Options) != 1 {
		t.Fatalf("%+v", got)
	}
	got, complete = parseGrokModels([]byte(`{"id":1,"result":{"_meta":{"modelState":` + state + `}}}`))
	if complete || len(got) != 3 {
		t.Fatalf("%+v", got)
	}
}

func TestOpenAIModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"b"},{"id":"-bad"},{"id":"a"}]}`))
	}))
	defer srv.Close()
	got, err := openAIModels(context.Background(), srv.URL+"/v1", "k")
	if err != nil || len(got) != 2 || got[0].ID != "a" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := openAIModels(context.Background(), srv.URL+"/v1", "wrong"); err == nil {
		t.Fatal("no error")
	}
}

func TestModelArgs(t *testing.T) {
	got := grok{model: "m", effort: "low", options: map[string]string{"fast": "true", "context": "1m"}}.modelArgs()
	if want := []string{"-m", "m[context=1m,fast=true]", "--reasoning-effort", "low"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestModelSettingsAreChecked(t *testing.T) {
	store := NewStore(t.TempDir(), nil)
	for _, bad := range []SettingsUpdate{
		{Provider: "claude", Effort: "--yolo"},
		{Provider: "grok", Model: "m", Options: map[string]string{"fast": "true],x=1"}},
		{Provider: "grok", Options: map[string]string{"a=b": "c"}},
	} {
		if _, err := store.Merge(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	set, err := store.Merge(SettingsUpdate{Provider: "grok", Model: "m", Effort: "high", Options: map[string]string{"fast": "true"}})
	if err != nil || set.Efforts["grok"] != "high" || set.Options["grok"]["fast"] != "true" {
		t.Fatal(set, err)
	}
}
