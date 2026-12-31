package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jdbnet/vantage/internal/ai"
)

// The assistant runs command line tools installed for the user and works from
// their computer, so it is only offered by the desktop app, to the signed-in
// operator and never to an API key.
func (s *Server) aiRoute(next http.HandlerFunc) http.HandlerFunc {
	return s.auth("", func(w http.ResponseWriter, r *http.Request) {
		if s.d.Mode != "desktop" {
			writeErr(w, http.StatusForbidden, "the AI assistant is only available in the desktop app")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next(w, r)
	})
}

func (s *Server) aiSettingsView(set ai.Settings) map[string]any {
	return map[string]any{
		"provider":  set.Provider,
		"models":    set.Models,
		"efforts":   set.Efforts,
		"options":   set.Options,
		"base_url":  set.BaseURL,
		"has_key":   set.APIKey != "",
		"providers": ai.Providers(),
	}
}

func (s *Server) handleGetAISettings(w http.ResponseWriter, _ *http.Request) {
	set, err := s.ai.Settings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.aiSettingsView(set))
}

func (s *Server) aiSettingsFrom(w http.ResponseWriter, r *http.Request) (ai.Settings, bool) {
	var body ai.SettingsUpdate
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return ai.Settings{}, false
	}
	set, err := s.ai.Merge(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return set, false
	}
	return set, true
}

func (s *Server) handlePutAISettings(w http.ResponseWriter, r *http.Request) {
	set, ok := s.aiSettingsFrom(w, r)
	if !ok {
		return
	}
	if err := s.ai.SaveSettings(set); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.aiSettingsView(set))
}

// handleAIModels takes unsaved settings, as the test does, so a saved key is
// only ever sent to the server it was saved for.
func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	set, ok := s.aiSettingsFrom(w, r)
	if !ok {
		return
	}
	models, err := ai.Models(r.Context(), set, s.ai)
	if err != nil {
		writeErr(w, http.StatusBadRequest, ai.Redact(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) handleTestAI(w http.ResponseWriter, r *http.Request) {
	set, ok := s.aiSettingsFrom(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := ai.Test(ctx, set, s.ai); err != nil {
		writeErr(w, http.StatusBadRequest, ai.Redact(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAIActivity(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.ai.Activity(200)})
}

// handleAIWS carries one chat about one open SSH session. The chat stops when
// the socket closes, so nothing runs with no one watching.
func (s *Server) handleAIWS(w http.ResponseWriter, r *http.Request) {
	if p := s.resolveAuth(r); p == nil || !p.session {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.d.Mode != "desktop" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	sess := s.d.Conns.Get(r.URL.Query().Get("conn_id"))
	if sess == nil {
		http.Error(w, "unknown connection", http.StatusNotFound)
		return
	}
	conn, err := s.upgr.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ai ws upgrade: %v", err)
		return
	}
	defer conn.Close()
	conn.SetReadLimit(256 << 10)

	// The chat must never wait on the network.
	out := make(chan ai.Event, 4096)
	quit := make(chan struct{})
	var writers sync.WaitGroup
	writers.Add(1)
	defer writers.Wait()
	defer close(quit)
	go func() {
		defer writers.Done()
		for {
			select {
			case <-quit:
				return
			case e := <-out:
				_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
				if err := conn.WriteJSON(e); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	emit := func(e ai.Event) {
		select {
		case out <- e:
		default:
			_ = conn.Close()
		}
	}

	hostID := sess.HostID
	if _, quick := s.quick.get(hostID); quick {
		hostID = ""
	}
	target := ai.SSHTarget(sess.SSHClient, sess.GetSFTP)
	chat := ai.NewChat(s.ai, target, hostID, sess.Label, emit)
	s.chats.Store(chat, conn)
	defer func() {
		chat.Close()
		s.chats.Delete(chat)
	}()
	chat.State()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			ID      string `json:"id"`
			Command string `json:"command"`
			Sudo    string `json:"sudo"`
			Mode    string `json:"mode"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "send":
			err = chat.Send(msg.Text)
		case "stop":
			chat.Stop()
		case "approve":
			chat.Decide(ai.Decision{ID: msg.ID, Approve: true, Command: msg.Command, Sudo: msg.Sudo})
		case "reject":
			chat.Decide(ai.Decision{ID: msg.ID, Reason: msg.Text})
		case "mode":
			chat.SetMode(ai.Mode(msg.Mode))
		case "clear":
			chat.Clear()
		case "explain":
			err = chat.Explain(msg.ID)
		case "ping":
			emit(ai.Event{Type: "pong"})
		}
		if err != nil {
			emit(ai.Event{Type: "error", Text: err.Error()})
		}
	}
}

// closeChats drops every assistant socket, which ends its chat.
func (s *Server) closeChats() {
	s.chats.Range(func(_, conn any) bool {
		_ = conn.(*websocket.Conn).Close()
		return true
	})
}
