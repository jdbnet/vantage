package httpapi

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jdbnet/vantage/internal/ai"
	"github.com/jdbnet/vantage/internal/auth"
	"github.com/jdbnet/vantage/internal/cryptox"
	"github.com/jdbnet/vantage/internal/explorer"
	"github.com/jdbnet/vantage/internal/model"
	"github.com/jdbnet/vantage/internal/sshx"
	"github.com/jdbnet/vantage/internal/store"
	"github.com/jdbnet/vantage/internal/syncx"
)

//go:embed all:dist
var distFS embed.FS

type Deps struct {
	Store           *store.Store
	Box             func() *cryptox.Box
	SetBox          func(*cryptox.Box)
	Jar             *auth.Jar
	Conns           *sshx.Registry
	DataDir         string
	Mode            string
	Listen          string
	Version         string
	NeedsSetup      func() bool
	Setup           func(username, password string) error
	Login           func(username, password string) error
	ChangePassword  func(current, newPassword string) error
	OnSettingsSaved func()
	SyncStatus      func() syncx.Status
	KickSync        func() error
}

type Server struct {
	d         Deps
	mux       *http.ServeMux
	logged    http.Handler
	upgr      websocket.Upgrader
	quick     quickBook
	transfers *transferBook
	remotes   *remotePool
	openHook  func(fileEnd, bool) (explorer.Explorer, func(), error)
	closing   atomic.Bool
	closeOnce sync.Once
	logins    loginLimiter
	setupMu   sync.Mutex
	ai        *ai.Store
	chats     sync.Map
}

func New(d Deps) *Server {
	s := &Server{
		d: d,
		upgr: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			Subprotocols:    []string{"guacamole"},
		},
		transfers: newTransferBook(),
		ai:        ai.NewStore(d.DataDir, d.Box),
	}
	s.upgr.CheckOrigin = s.checkOrigin
	s.remotes = newRemotePool(s)
	mux := http.NewServeMux()
	s.mux = mux

	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("GET /api/health", s.handleHealth)

	mux.HandleFunc("GET /api/identities", s.auth("read:hosts", s.handleListIdentities))
	mux.HandleFunc("POST /api/identities", s.auth("write:hosts", s.handleCreateIdentity))
	mux.HandleFunc("PATCH /api/identities/{id}", s.auth("write:hosts", s.handlePatchIdentity))
	mux.HandleFunc("DELETE /api/identities/{id}", s.auth("write:hosts", s.handleDeleteIdentity))

	mux.HandleFunc("GET /api/snippets", s.auth("read:hosts", s.handleListSnippets))
	mux.HandleFunc("POST /api/snippets", s.auth("write:hosts", s.handleCreateSnippet))
	mux.HandleFunc("PATCH /api/snippets/{id}", s.auth("write:hosts", s.handlePatchSnippet))
	mux.HandleFunc("DELETE /api/snippets/{id}", s.auth("write:hosts", s.handleDeleteSnippet))

	mux.HandleFunc("GET /api/folders", s.auth("read:hosts", s.handleListFolders))
	mux.HandleFunc("POST /api/folders", s.auth("write:hosts", s.handleCreateFolder))
	mux.HandleFunc("PATCH /api/folders/{id}", s.auth("write:hosts", s.handlePatchFolder))
	mux.HandleFunc("DELETE /api/folders/{id}", s.auth("write:hosts", s.handleDeleteFolder))
	mux.HandleFunc("GET /api/browse", s.auth("read:hosts", s.handleBrowse))

	mux.HandleFunc("GET /api/hosts", s.auth("read:hosts", s.handleListHosts))
	mux.HandleFunc("POST /api/hosts", s.auth("write:hosts", s.handleCreateHost))
	mux.HandleFunc("PATCH /api/hosts/{id}", s.auth("write:hosts", s.handlePatchHost))
	mux.HandleFunc("DELETE /api/hosts/{id}", s.auth("write:hosts", s.handleDeleteHost))
	mux.HandleFunc("GET /api/hosts/{id}/ping", s.auth("read:hosts", s.handlePingHost))
	mux.HandleFunc("POST /api/hosts/ping", s.auth("read:hosts", s.handlePingHosts))
	mux.HandleFunc("GET /api/tags", s.auth("read:hosts", s.handleListTags))

	mux.HandleFunc("GET /api/audit/connections", s.auth("read:audit", s.handleAudit))
	mux.HandleFunc("GET /api/api-keys/scopes", s.auth("", s.handleAPIKeyScopes))
	mux.HandleFunc("GET /api/api-keys", s.auth("", s.handleListAPIKeys))
	mux.HandleFunc("POST /api/api-keys", s.auth("", s.handleCreateAPIKey))
	mux.HandleFunc("DELETE /api/api-keys/{id}", s.auth("", s.handleDeleteAPIKey))

	mux.HandleFunc("GET /api/settings", s.auth("", s.handleGetSettings))
	mux.HandleFunc("PATCH /api/settings", s.auth("", s.handlePatchSettings))
	mux.HandleFunc("POST /api/settings/test-guacd", s.auth("", s.handleTestGuacd))
	mux.HandleFunc("POST /api/settings/test-shared", s.auth("", s.handleTestShared))
	mux.HandleFunc("POST /api/password", s.auth("", s.handleChangePassword))
	mux.HandleFunc("GET /api/export", s.auth("", s.handleExport))
	mux.HandleFunc("POST /api/import", s.auth("", s.handleImport))

	mux.HandleFunc("GET /api/sync/files", s.auth("sync", s.handleSyncFileList))
	mux.HandleFunc("GET /api/sync/drive", s.auth("sync", s.handleSyncDrive))
	mux.HandleFunc("GET /api/sync/files/content", s.auth("sync", s.handleSyncFileGet))
	mux.HandleFunc("PUT /api/sync/files/content", s.auth("sync", s.handleSyncFilePut))
	mux.HandleFunc("DELETE /api/sync/files/content", s.auth("sync", s.handleSyncFileDelete))
	mux.HandleFunc("GET /api/sync/changes", s.auth("sync", s.handleSyncChanges))
	mux.HandleFunc("GET /api/sync/snapshot", s.auth("sync", s.handleSyncSnapshot))
	mux.HandleFunc("POST /api/sync/push", s.auth("sync", s.handleSyncPush))
	mux.HandleFunc("GET /api/sync/status", s.auth("", s.handleSyncStatus))
	mux.HandleFunc("POST /api/sync/resync", s.auth("", s.handleSyncResync))
	mux.HandleFunc("GET /api/inventory/head", s.auth("read:hosts", s.handleInventoryHead))
	mux.HandleFunc("/ws/sync", s.handleSyncWS)
	mux.HandleFunc("POST /api/quick-connect", s.auth("terminal:connect", s.handleQuickConnect))
	mux.HandleFunc("DELETE /api/quick-connect/{id}", s.auth("terminal:connect", s.handleQuickForget))
	mux.HandleFunc("/ws/terminal", s.handleTerminalWS)
	mux.HandleFunc("/ws/guac", s.handleGuacWS)

	// An empty scope keeps tunnels to the signed-in operator, not API keys.
	mux.HandleFunc("GET /api/tunnels/{cid}", s.auth("", s.handleListTunnels))
	mux.HandleFunc("POST /api/tunnels/{cid}", s.auth("", s.handleOpenTunnel))
	mux.HandleFunc("DELETE /api/tunnels/{cid}/{id}", s.auth("", s.handleCloseTunnel))

	mux.HandleFunc("GET /api/ai/settings", s.aiRoute(s.handleGetAISettings))
	mux.HandleFunc("PUT /api/ai/settings", s.aiRoute(s.handlePutAISettings))
	mux.HandleFunc("POST /api/ai/test", s.aiRoute(s.handleTestAI))
	mux.HandleFunc("POST /api/ai/models", s.aiRoute(s.handleAIModels))
	mux.HandleFunc("GET /api/ai/activity", s.aiRoute(s.handleAIActivity))
	mux.HandleFunc("/ws/ai", s.handleAIWS)

	mux.HandleFunc("POST /api/sftp/{cid}/list", s.auth("sftp:manage", s.handleSftpList))
	mux.HandleFunc("POST /api/sftp/{cid}/mkdir", s.auth("sftp:manage", s.handleSftpMkdir))
	mux.HandleFunc("POST /api/sftp/{cid}/remove", s.auth("sftp:manage", s.handleSftpRemove))
	mux.HandleFunc("POST /api/sftp/{cid}/rename", s.auth("sftp:manage", s.handleSftpRename))
	mux.HandleFunc("POST /api/sftp/{cid}/upload", s.auth("sftp:manage", s.handleSftpUpload))
	mux.HandleFunc("GET /api/sftp/{cid}/download", s.auth("sftp:manage", s.handleSftpDownload))
	mux.HandleFunc("GET /api/sftp/{cid}/stream", s.auth("sftp:manage", s.handleSftpStream))

	mux.HandleFunc("POST /api/local/list", s.auth("sftp:manage", s.handleLocalList))
	mux.HandleFunc("POST /api/local/mkdir", s.auth("sftp:manage", s.handleLocalMkdir))
	mux.HandleFunc("POST /api/local/rename", s.auth("sftp:manage", s.handleLocalRename))
	mux.HandleFunc("POST /api/local/remove", s.auth("sftp:manage", s.handleLocalRemove))
	mux.HandleFunc("POST /api/local/upload", s.auth("sftp:manage", s.handleLocalUpload))
	mux.HandleFunc("GET /api/local/download", s.auth("sftp:manage", s.handleLocalDownload))
	mux.HandleFunc("GET /api/local/stream", s.auth("sftp:manage", s.handleLocalStream))

	mux.HandleFunc("GET /api/remotes", s.auth("sftp:manage", s.handleListRemotes))
	mux.HandleFunc("POST /api/remotes", s.auth("sftp:manage", s.handleCreateRemote))
	mux.HandleFunc("GET /api/remotes/protocols", s.auth("sftp:manage", s.handleRemoteProtocols))
	mux.HandleFunc("POST /api/remotes/test", s.auth("sftp:manage", s.handleTestRemote))
	mux.HandleFunc("POST /api/remotes/host-key", s.auth("sftp:manage", s.handleTrustHostKey))
	mux.HandleFunc("PUT /api/remotes/{id}", s.auth("sftp:manage", s.handleUpdateRemote))
	mux.HandleFunc("DELETE /api/remotes/{id}", s.auth("sftp:manage", s.handleDeleteRemote))
	mux.HandleFunc("POST /api/remotes/{id}/test", s.auth("sftp:manage", s.handleTestRemote))
	mux.HandleFunc("POST /api/remotes/{id}/host-key", s.auth("sftp:manage", s.handleTrustHostKey))
	mux.HandleFunc("POST /api/remotes/{id}/list", s.auth("sftp:manage", s.handleRemoteList))
	mux.HandleFunc("POST /api/remotes/{id}/mkdir", s.auth("sftp:manage", s.handleRemoteMkdir))
	mux.HandleFunc("POST /api/remotes/{id}/rename", s.auth("sftp:manage", s.handleRemoteRename))
	mux.HandleFunc("POST /api/remotes/{id}/remove", s.auth("sftp:manage", s.handleRemoteRemove))
	mux.HandleFunc("POST /api/remotes/{id}/upload", s.auth("sftp:manage", s.handleRemoteUpload))
	mux.HandleFunc("GET /api/remotes/{id}/stream", s.auth("sftp:manage", s.handleRemoteStream))

	mux.HandleFunc("POST /api/files/transfers", s.auth("sftp:manage", s.handleCreateTransfer))
	mux.HandleFunc("GET /api/files/transfers", s.auth("sftp:manage", s.handleListTransfers))
	mux.HandleFunc("POST /api/files/transfers/{id}/cancel", s.auth("sftp:manage", s.handleCancelTransfer))
	mux.HandleFunc("POST /api/files/transfers/{id}/resolve", s.auth("sftp:manage", s.handleResolveTransfer))
	mux.HandleFunc("POST /api/files/sessions/{cid}/cancel", s.auth("sftp:manage", s.handleCancelSessionTransfers))

	mux.HandleFunc("POST /api/shared/{host_id}/list", s.auth("sftp:manage", s.handleSharedList))
	mux.HandleFunc("POST /api/shared/{host_id}/mkdir", s.auth("sftp:manage", s.handleSharedMkdir))
	mux.HandleFunc("POST /api/shared/{host_id}/remove", s.auth("sftp:manage", s.handleSharedRemove))
	mux.HandleFunc("POST /api/shared/{host_id}/rename", s.auth("sftp:manage", s.handleSharedRename))
	mux.HandleFunc("POST /api/shared/{host_id}/upload", s.auth("sftp:manage", s.handleSharedUpload))
	mux.HandleFunc("GET /api/shared/{host_id}/download", s.auth("sftp:manage", s.handleSharedDownload))

	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		log.Printf("embed dist: %v", err)
	}
	fileServer := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api") || strings.HasPrefix(r.URL.Path, "/ws") {
			http.NotFound(w, r)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		f, err := sub.Open(p)
		if err != nil {
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		_ = f.Close()
		fileServer.ServeHTTP(w, r)
	})
	s.logged = s.withLogs(s.desktopUploadCORS(mux))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.logged == nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	if s.closing.Load() {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	s.logged.ServeHTTP(w, r)
}

func (s *Server) MarkClosing() {
	if s == nil {
		return
	}
	s.closing.Store(true)
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.MarkClosing()
		s.closeChats()
		if s.transfers != nil {
			s.transfers.cancelAll()
		}
		if s.remotes != nil {
			s.remotes.close()
		}
	})
}

type principal struct {
	session bool
	scopes  []string
}

func requestToken(r *http.Request) string {
	if t := bearer(r); t != "" {
		return t
	}
	if t := strings.TrimSpace(r.Header.Get("X-Vantage-Session")); t != "" {
		return t
	}
	return r.URL.Query().Get("token")
}

func (s *Server) sessionUser(r *http.Request) (string, bool) {
	if u, err := s.d.Jar.User(r); err == nil {
		return u, true
	}
	tok := requestToken(r)
	if tok == "" {
		return "", false
	}
	u, err := s.d.Jar.Parse(tok)
	if err != nil {
		return "", false
	}
	return u, true
}

func (s *Server) resolveAuth(r *http.Request) *principal {
	if _, ok := s.sessionUser(r); ok {
		return &principal{session: true}
	}
	token := requestToken(r)
	if token == "" {
		return nil
	}
	p, err := s.d.Store.LookupAPIKey(token)
	if err != nil {
		return nil
	}
	return &principal{scopes: p.Scopes}
}

// checkOrigin stops another site opening a socket with the browser's cookie.
// A request that carries its own valid token is allowed from anywhere.
func (s *Server) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if u, err := url.Parse(origin); err == nil {
		if strings.EqualFold(u.Host, r.Host) || strings.EqualFold(u.Host, r.Header.Get("X-Forwarded-Host")) {
			return true
		}
	}
	if s.d.Mode == "desktop" && isDesktopOrigin(origin) {
		return true
	}
	tok := requestToken(r)
	if tok == "" {
		return false
	}
	if _, err := s.d.Jar.Parse(tok); err == nil {
		return true
	}
	_, err := s.d.Store.LookupAPIKey(tok)
	return err == nil
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Server) auth(scope string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := s.resolveAuth(r)
		if p == nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		// An empty scope means a signed-in operator only, never an API key.
		if !p.session && (scope == "" || !store.HasScope(p.scopes, scope)) {
			writeErr(w, http.StatusForbidden, "forbidden")
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	if status >= 500 {
		log.Printf("error %d: %s", status, msg)
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": msg})
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

func (s *Server) requireBox() (*cryptox.Box, error) {
	b := s.d.Box()
	if b == nil {
		return nil, errors.New("vault is locked; sign in first")
	}
	return b, nil
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if !s.d.NeedsSetup() {
		writeErr(w, http.StatusConflict, "already set up")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Username) == "" || body.Password == "" {
		writeErr(w, http.StatusBadRequest, "username and password required")
		return
	}
	if err := s.d.Setup(strings.TrimSpace(body.Username), body.Password); err != nil {
		log.Printf("setup failed user=%q from %s: %v", strings.TrimSpace(body.Username), reqIP(r), err)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tok, err := s.d.Jar.Issue(w, strings.TrimSpace(body.Username))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	log.Printf("setup ok user=%q from %s", strings.TrimSpace(body.Username), reqIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": tok})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	user := strings.TrimSpace(body.Username)
	key := loginKey(r)
	if !s.logins.take(key, time.Now()) {
		log.Printf("login refused user=%q from %s: too many attempts", user, reqIP(r))
		writeErr(w, http.StatusTooManyRequests, "too many failed attempts; try again in a few minutes")
		return
	}
	if err := s.d.Login(user, body.Password); err != nil {
		log.Printf("login failed user=%q from %s", user, reqIP(r))
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	s.logins.clear(key)
	tok, err := s.d.Jar.Issue(w, user)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	log.Printf("login ok user=%q from %s", user, reqIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": tok})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	log.Printf("logout from %s", reqIP(r))
	s.d.Jar.Clear(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	st, _ := s.d.Store.LoadSettings()
	_, logged := s.sessionUser(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"logged_in":         logged,
		"needs_setup":       s.d.NeedsSetup(),
		"app_version":       s.d.Version,
		"audit_log_enabled": st.AuditLogEnabled,
		"mode":              s.d.Mode,
		"listen":            s.d.Listen,
		"accent_color":      st.AccentColor,
	})
}

// handleHealth is an unauthenticated liveness probe used by container
// healthchecks; it verifies the HTTP server and the database are working.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.d.Store.DB().PingContext(ctx); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListIdentities(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Store.ListIdentities()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.attachIdentityUsernames(items)
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) attachIdentityUsernames(items []model.Identity) {
	box, err := s.requireBox()
	if err != nil {
		return
	}
	blobs, err := s.d.Store.IdentityBlobs()
	if err != nil {
		return
	}
	for i := range items {
		blob := blobs[items[i].ID]
		if blob == "" {
			continue
		}
		items[i].Username = secretUsername(box, blob)
	}
}

func (s *Server) handleCreateIdentity(w http.ResponseWriter, r *http.Request) {
	box, err := s.requireBox()
	if err != nil {
		writeErr(w, 503, err.Error())
		return
	}
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	id, err := s.createIdentityFromBody(box, body)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"id": id})
}

func (s *Server) createIdentityFromBody(box *cryptox.Box, body map[string]any) (string, error) {
	label := strings.TrimSpace(asString(body["label"]))
	authType := asString(body["auth_type"])
	user := strings.TrimSpace(firstString(body, "ssh_username", "username"))
	if label == "" || user == "" || (authType != "password" && authType != "publickey") {
		return "", errors.New("label, auth_type, ssh_username required")
	}
	sec := model.IdentitySecret{Username: user, Domain: asString(body["domain"])}
	var passEnc *string
	if authType == "password" {
		sec.Password = asString(body["password"])
		if sec.Password == "" {
			return "", errors.New("password required")
		}
	} else {
		sec.PrivateKey = asString(body["private_key"])
		if sec.PrivateKey == "" {
			return "", errors.New("private_key required")
		}
		if kp := asString(body["key_passphrase"]); kp != "" {
			enc, err := box.Encrypt(kp)
			if err != nil {
				return "", err
			}
			passEnc = &enc
		}
	}
	raw, _ := json.Marshal(sec)
	blob, err := box.Encrypt(string(raw))
	if err != nil {
		return "", err
	}
	return s.d.Store.CreateIdentity(label, model.AuthType(authType), blob, passEnc)
}

func (s *Server) handlePatchIdentity(w http.ResponseWriter, r *http.Request) {
	box, err := s.requireBox()
	if err != nil {
		writeErr(w, 503, err.Error())
		return
	}
	id := r.PathValue("id")
	rec, err := s.d.Store.GetIdentity(id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	plain, err := box.Decrypt(rec.Blob)
	if err != nil {
		writeErr(w, 500, "cannot update identity")
		return
	}
	var sec model.IdentitySecret
	_ = json.Unmarshal([]byte(plain), &sec)
	if u := strings.TrimSpace(firstString(body, "ssh_username", "username")); u != "" {
		sec.Username = u
	}
	if p := asString(body["password"]); p != "" {
		sec.Password = p
	}
	if k := asString(body["private_key"]); k != "" {
		sec.PrivateKey = k
	}
	if d := asString(body["domain"]); d != "" {
		sec.Domain = d
	}
	raw, _ := json.Marshal(sec)
	blob, err := box.Encrypt(string(raw))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	label := strings.TrimSpace(asString(body["label"]))
	passSet := false
	var pass *string
	if _, ok := body["key_passphrase"]; ok {
		passSet = true
		if kp := asString(body["key_passphrase"]); kp != "" {
			enc, err := box.Encrypt(kp)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			pass = &enc
		}
	}
	if err := s.d.Store.UpdateIdentity(id, label, blob, pass, passSet); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleDeleteIdentity(w http.ResponseWriter, r *http.Request) {
	err := s.d.Store.DeleteIdentity(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "not found")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeErr(w, 409, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleListSnippets(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Store.ListSnippets()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) handleCreateSnippet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label   string `json:"label"`
		Command string `json:"command"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Label) == "" || body.Command == "" {
		writeErr(w, 400, "label and command required")
		return
	}
	id, err := s.d.Store.CreateSnippet(strings.TrimSpace(body.Label), body.Command)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"id": id})
}

func (s *Server) handlePatchSnippet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label   *string `json:"label"`
		Command *string `json:"command"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if err := s.d.Store.UpdateSnippet(r.PathValue("id"), body.Label, body.Command); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleDeleteSnippet(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteSnippet(r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleListFolders(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Store.ListFolders()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) handleCreateFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label    string  `json:"label"`
		ParentID *string `json:"parent_id"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Label) == "" {
		writeErr(w, 400, "label required")
		return
	}
	id, err := s.d.Store.CreateFolder(strings.TrimSpace(body.Label), emptyNil(body.ParentID))
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"id": id})
}

func (s *Server) handlePatchFolder(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	label := strings.TrimSpace(asString(body["label"]))
	// A parent_id of null moves the folder to the root; leaving it out keeps it.
	raw, parentSet := body["parent_id"]
	if err := s.d.Store.UpdateFolder(r.PathValue("id"), label, asOptString(raw), parentSet); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "not found")
			return
		}
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleDeleteFolder(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteFolder(r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	fid := r.URL.Query().Get("folder_id")
	var folderID *string
	if fid != "" && fid != "root" {
		folderID = &fid
	}
	res, err := s.d.Store.Browse(folderID, q)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.attachHostUsernames(res.Hosts)
	writeJSON(w, 200, res)
}

func (s *Server) handleListHosts(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Store.ListHosts()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.attachHostUsernames(items)
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) attachHostUsernames(items []model.Host) {
	box, err := s.requireBox()
	if err != nil {
		return
	}
	identBlobs, _ := s.d.Store.IdentityBlobs()
	inlineBlobs, _ := s.d.Store.InlineIdentityBlobs()
	for i := range items {
		blob := ""
		if items[i].HasInlineIdentity {
			blob = inlineBlobs[items[i].ID]
		} else if items[i].IdentityID != nil && identBlobs != nil {
			blob = identBlobs[*items[i].IdentityID]
		}
		if blob == "" {
			continue
		}
		items[i].SSHUsername = secretUsername(box, blob)
	}
}

func secretUsername(box *cryptox.Box, blob string) string {
	plain, err := box.Decrypt(blob)
	if err != nil {
		return ""
	}
	var sec model.IdentitySecret
	if err := json.Unmarshal([]byte(plain), &sec); err != nil {
		return ""
	}
	return sec.Username
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Store.ListTags()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) handleCreateHost(w http.ResponseWriter, r *http.Request) {
	box, err := s.requireBox()
	if err != nil {
		writeErr(w, 503, err.Error())
		return
	}
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	wri, err := s.hostWriteFromBody(box, body, true)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	id, err := s.d.Store.CreateHost(wri)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{"id": id})
}

func (s *Server) handlePatchHost(w http.ResponseWriter, r *http.Request) {
	box, err := s.requireBox()
	if err != nil {
		writeErr(w, 503, err.Error())
		return
	}
	id := r.PathValue("id")
	cur, err := s.d.Store.GetHostRecord(id)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	merged := map[string]any{
		"label": cur.Host.Label, "hostname": cur.Host.Hostname, "port": cur.Host.Port,
		"protocol": cur.Host.Protocol, "folder_id": cur.Host.FolderID, "identity_id": cur.Host.IdentityID,
		"jump_host_id": cur.Host.JumpHostID,
	}
	for k, v := range body {
		merged[k] = v
	}
	if keepExistingInline(body, cur.InlineBlob != nil) {
		merged["use_inline_identity"] = true
		merged["_keep_inline"] = true
	}
	keepPassphrase := fillInlineSecret(box, merged, cur)
	wri, err := s.hostWriteFromBody(box, merged, false)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if keepPassphrase && wri.InlineBlob != nil {
		wri.InlinePassphrase = cur.InlinePassphrase
	}
	if keep, _ := merged["_keep_inline"].(bool); keep && wri.InlineBlob == nil {
		wri.InlineAuthType = cur.InlineAuthType
		wri.InlineBlob = cur.InlineBlob
		wri.InlinePassphrase = cur.InlinePassphrase
		wri.IdentityID = nil
	}
	if tags, ok := body["tags"]; ok {
		wri.Tags = asStringSlice(tags)
	} else {
		wri.Tags = nil
	}
	if err := s.d.Store.UpdateHost(id, wri); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// fillInlineSecret copies the stored one-time secret into an edit that leaves
// the password or key blank, which means "keep it". It reports whether the
// stored key passphrase should be kept too.
func fillInlineSecret(box *cryptox.Box, body map[string]any, cur store.HostRecord) bool {
	if use, _ := body["use_inline_identity"].(bool); !use {
		return false
	}
	if keep, _ := body["_keep_inline"].(bool); keep || cur.InlineBlob == nil || cur.InlineAuthType == nil {
		return false
	}
	authType := asString(body["auth_type"])
	if authType == "" {
		authType = *cur.InlineAuthType
		body["auth_type"] = authType
	}
	if authType != *cur.InlineAuthType {
		return false
	}
	plain, err := box.Decrypt(*cur.InlineBlob)
	if err != nil {
		return false
	}
	var sec model.IdentitySecret
	if json.Unmarshal([]byte(plain), &sec) != nil {
		return false
	}
	if firstString(body, "ssh_username", "username") == "" {
		body["ssh_username"] = sec.Username
	}
	if _, ok := body["domain"]; !ok {
		body["domain"] = sec.Domain
	}
	if authType == "password" {
		if asString(body["password"]) == "" {
			body["password"] = sec.Password
		}
		return false
	}
	if asString(body["private_key"]) != "" {
		return false
	}
	body["private_key"] = sec.PrivateKey
	return asString(body["key_passphrase"]) == ""
}

// keepExistingInline preserves a one-time secret across patches that do not mention credentials.
// Sending identity_id, or use_inline_identity, replaces that secret.
func keepExistingInline(body map[string]any, hasInline bool) bool {
	if !hasInline {
		return false
	}
	if _, ok := body["use_inline_identity"]; ok {
		return false
	}
	if _, ok := body["identity_id"]; ok {
		return false
	}
	return true
}

func (s *Server) handleDeleteHost(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteHost(r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "not found")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	if s.ai != nil {
		_ = s.ai.DeleteHistory(r.PathValue("id"))
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) hostWriteFromBody(box *cryptox.Box, body map[string]any, creating bool) (store.HostWrite, error) {
	var w store.HostWrite
	w.Label = strings.TrimSpace(asString(body["label"]))
	w.Hostname = strings.TrimSpace(asString(body["hostname"]))
	if w.Label == "" || w.Hostname == "" {
		return w, errors.New("label, hostname required")
	}
	w.Port = asInt(body["port"], 22)
	proto := asString(body["protocol"])
	if proto == "" {
		proto = "ssh"
	}
	w.Protocol = model.Protocol(proto)
	w.FolderID = asOptString(body["folder_id"])
	w.JumpHostID = asOptString(body["jump_host_id"])
	if tags, ok := body["tags"]; ok {
		w.Tags = asStringSlice(tags)
	}
	useInline, _ := body["use_inline_identity"].(bool)
	if useInline {
		authType := asString(body["auth_type"])
		user := strings.TrimSpace(firstString(body, "ssh_username", "username"))
		if creating {
			if w.Protocol != model.ProtocolSSH {
				authType = "password"
			}
			if authType == "" {
				return w, errors.New("auth_type required for inline identity")
			}
			if user == "" && w.Protocol != model.ProtocolVNC {
				return w, errors.New("username required for inline identity")
			}
		}
		if authType != "" && (user != "" || w.Protocol == model.ProtocolVNC) {
			sec := model.IdentitySecret{Username: user, Domain: asString(body["domain"])}
			if authType == "password" {
				sec.Password = asString(body["password"])
			} else {
				sec.PrivateKey = asString(body["private_key"])
				if kp := asString(body["key_passphrase"]); kp != "" {
					enc, err := box.Encrypt(kp)
					if err != nil {
						return w, err
					}
					w.InlinePassphrase = &enc
				}
			}
			raw, _ := json.Marshal(sec)
			blob, err := box.Encrypt(string(raw))
			if err != nil {
				return w, err
			}
			w.InlineAuthType = &authType
			w.InlineBlob = &blob
		}
		w.IdentityID = nil
	} else {
		w.IdentityID = asOptString(body["identity_id"])
		if creating && w.IdentityID == nil {
			return w, errors.New("identity_id required when not using inline identity")
		}
	}
	return w, nil
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	var days *int
	if v := r.URL.Query().Get("days_back"); v != "" {
		n, _ := strconv.Atoi(v)
		days = &n
	}
	items, err := s.d.Store.ListAudit(limit, days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) handleAPIKeyScopes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"items": store.DefaultScopes})
}

func (s *Server) handleListAPIKeys(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Store.ListAPIKeys()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) handleCreateAPIKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label     string   `json:"label"`
		Scopes    []string `json:"scopes"`
		ExpiresAt *string  `json:"expires_at"`
	}
	if err := readJSON(r, &body); err != nil || strings.TrimSpace(body.Label) == "" || len(body.Scopes) == 0 {
		writeErr(w, 400, "label and scopes required")
		return
	}
	k, secret, err := s.d.Store.CreateAPIKey(strings.TrimSpace(body.Label), body.Scopes, body.ExpiresAt)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]any{
		"id": k.ID, "label": k.Label, "key_prefix": k.KeyPrefix, "scopes": k.Scopes,
		"expires_at": k.ExpiresAt, "key": secret,
	})
}

func (s *Server) handleDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteAPIKey(r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, 404, "not found")
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Store.LoadSettings()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.describeNode(&st)
	writeJSON(w, 200, st)
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	patch := map[string]string{}
	for k, v := range body {
		// Blank keeps the stored key; an explicit null removes it.
		if k == "sync_api_key" && v != nil && asString(v) == "" {
			continue
		}
		switch t := v.(type) {
		case bool:
			if t {
				patch[k] = "true"
			} else {
				patch[k] = "false"
			}
		case float64:
			patch[k] = strconv.Itoa(int(t))
		default:
			patch[k] = asString(v)
		}
	}
	if s.d.Mode == "desktop" {
		delete(patch, "shared_files_dir")
		delete(patch, "guacd_drive_path")
		delete(patch, "listen_addr")
	}
	if err := s.d.Store.SaveSettings(patch); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if s.d.OnSettingsSaved != nil {
		s.d.OnSettingsSaved()
	}
	st, _ := s.d.Store.LoadSettings()
	s.describeNode(&st)
	writeJSON(w, 200, st)
}

// describeNode fills in the settings that come from the process, not the store.
func (s *Server) describeNode(st *model.Settings) {
	st.Mode = s.d.Mode
	st.SharedFilesDir = s.sharedFilesDir(*st)
	if os.Getuid() >= 0 {
		st.RunAs = processUser()
	}
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	if s.d.SyncStatus == nil {
		writeJSON(w, 200, syncx.Status{Enabled: false})
		return
	}
	writeJSON(w, 200, s.d.SyncStatus())
}

func (s *Server) handleSyncResync(w http.ResponseWriter, r *http.Request) {
	if s.d.Mode != "desktop" || s.d.KickSync == nil {
		writeErr(w, 404, "sync client is only available on the desktop app")
		return
	}
	if err := s.d.KickSync(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleInventoryHead(w http.ResponseWriter, r *http.Request) {
	n, err := s.d.Store.HeadSeq()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	activity, err := s.d.Store.ActivityMark()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"head": n, "activity": activity})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	if s.d.ChangePassword == nil {
		writeErr(w, 500, "password change is not available")
		return
	}
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if err := s.d.ChangePassword(body.Current, body.New); err != nil {
		msg := err.Error()
		if msg == "invalid credentials" {
			writeErr(w, 401, msg)
			return
		}
		if msg == "vault locked" {
			writeErr(w, 503, msg)
			return
		}
		writeErr(w, 400, msg)
		return
	}
	// Sign out every other session, then give this one a new token.
	user, _ := s.sessionUser(r)
	if err := s.d.Jar.Rotate(); err != nil {
		writeErr(w, 500, "password changed, but other sessions could not be signed out: "+err.Error())
		return
	}
	tok, err := s.d.Jar.Issue(w, user)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "session": tok})
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		b, _ := json.Marshal(v)
		s := strings.Trim(string(b), `"`)
		if s == "null" {
			return ""
		}
		return s
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := asString(m[k]); s != "" {
			return s
		}
	}
	return ""
}

func asInt(v any, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, err := strconv.Atoi(t)
		if err == nil {
			return n
		}
	}
	return def
}

func asOptString(v any) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(asString(v))
	if s == "" || s == "null" {
		return nil
	}
	return &s
}

func asStringSlice(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			out = append(out, asString(x))
		}
		return out
	case []string:
		return t
	}
	return nil
}

func emptyNil(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}
