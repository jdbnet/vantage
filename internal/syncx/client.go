package syncx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jdbnet/vantage/internal/cryptox"
	"github.com/jdbnet/vantage/internal/model"
	"github.com/jdbnet/vantage/internal/store"
)

type Status struct {
	Enabled       bool    `json:"enabled"`
	Configured    bool    `json:"configured"`
	VaultLocked   bool    `json:"vault_locked"`
	WSConnected   bool    `json:"ws_connected"`
	LastSuccessAt *string `json:"last_success_at"`
	LastError     string  `json:"last_error"`
	LastErrorAt   *string `json:"last_error_at"`
}

type Client struct {
	st      *store.Store
	boxFn   func() *cryptox.Box
	dataDir string

	stop     chan struct{}
	kick     chan struct{}
	fileKick chan struct{}

	mu            sync.Mutex
	stopped       bool
	lastPush      int64
	configured    bool
	vaultLocked   bool
	wsConnected   bool
	lastSuccessAt time.Time
	lastError     string
	lastErrorAt   time.Time

	needSnapshot bool
	pushRejects  int

	wsMu sync.Mutex
	ws   *websocket.Conn
}

func StartClient(st *store.Store, boxFn func() *cryptox.Box, dataDir string) *Client {
	c := &Client{
		st:           st,
		boxFn:        boxFn,
		dataDir:      dataDir,
		stop:         make(chan struct{}),
		kick:         make(chan struct{}, 1),
		fileKick:     make(chan struct{}, 1),
		needSnapshot: false,
	}
	go c.loop()
	go c.fileLoop()
	return c
}

func (c *Client) Stop() {
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.stopped = true
	close(c.stop)
	c.mu.Unlock()
	c.closeWS()
}

func (c *Client) Kick() {
	c.mu.Lock()
	c.lastPush = 0
	c.needSnapshot = true
	c.pushRejects = 0
	c.lastError = ""
	c.mu.Unlock()
	if c.st != nil {
		_ = c.st.SetMeta(syncPullHeadKey, "0")
	}
	c.closeWS()
	select {
	case c.kick <- struct{}{}:
	default:
	}
	if c.fileKick != nil {
		select {
		case c.fileKick <- struct{}{}:
		default:
		}
	}
}

func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{
		Enabled:     true,
		Configured:  c.configured,
		VaultLocked: c.vaultLocked,
		WSConnected: c.wsConnected,
		LastError:   c.lastError,
	}
	if !c.lastSuccessAt.IsZero() {
		s := c.lastSuccessAt.UTC().Format(time.RFC3339)
		st.LastSuccessAt = &s
	}
	if !c.lastErrorAt.IsZero() {
		s := c.lastErrorAt.UTC().Format(time.RFC3339)
		st.LastErrorAt = &s
	}
	return st
}

func (c *Client) loop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.stop:
			return
		default:
		}
		c.pushPull()
		select {
		case <-c.stop:
			return
		case <-c.kick:
			continue
		default:
		}
		c.connectWS()
		select {
		case <-c.stop:
			return
		case <-c.kick:
			continue
		case <-ticker.C:
		}
	}
}

func (c *Client) pushPull() {
	settings, err := c.st.LoadSettings()
	if err != nil || settings.SyncURL == "" {
		c.setIdle(false, false)
		return
	}
	key, ok, _ := c.st.SyncAPIKey()
	if !ok || key == "" {
		c.setIdle(false, false)
		return
	}
	box := c.boxFn()
	if box == nil {
		c.setIdle(true, true)
		return
	}
	c.setIdle(true, false)
	base := strings.TrimRight(settings.SyncURL, "/")
	c.mu.Lock()
	lastPush := c.lastPush
	wantSnapshot := c.needSnapshot
	c.mu.Unlock()
	c.push(box, base, key, lastPush)
	if wantSnapshot {
		if err := pullSnapshot(c.st, box, base, key); err != nil {
			if !isHTTPStatus(err, 404) {
				c.setError(fmt.Errorf("sync snapshot: %w", err))
				log.Printf("sync snapshot: %v", err)
			}
		}
		c.mu.Lock()
		c.needSnapshot = false
		c.mu.Unlock()
	}
	if err := pullRemote(c.st, box, base, key); err != nil {
		c.setError(err)
		log.Printf("sync pull: %v", err)
		return
	}
	c.setSuccess()
}

// A batch the server cannot apply is retried, then passed over so that later
// changes still sync.
const maxPushRejects = 5

const skippedPrefix = "sync skipped changes:"

type rejectedPush struct {
	seq int64
}

func (e rejectedPush) Error() string { return "push: the server could not apply every change" }

func (c *Client) push(box *cryptox.Box, base, key string, last int64) {
	err := pushLocal(c.st, box, base, key, &last)
	c.mu.Lock()
	var rejected rejectedPush
	switch {
	case err == nil:
		c.lastPush, c.pushRejects = last, 0
	case errors.As(err, &rejected):
		c.pushRejects++
		if c.pushRejects >= maxPushRejects {
			c.lastPush, c.pushRejects = rejected.seq, 0
			err = fmt.Errorf("%s the server rejected some; use Resync to try again", skippedPrefix)
		}
	}
	c.mu.Unlock()
	if err != nil {
		c.setError(err)
		log.Printf("sync push: %v", err)
	}
}

func (c *Client) setIdle(configured, vaultLocked bool) {
	c.mu.Lock()
	c.configured = configured
	c.vaultLocked = vaultLocked
	c.mu.Unlock()
}

func (c *Client) setError(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	// Keep the notice about skipped changes until a resync.
	if strings.HasPrefix(c.lastError, skippedPrefix) {
		c.mu.Unlock()
		return
	}
	c.lastError = err.Error()
	c.lastErrorAt = time.Now()
	c.mu.Unlock()
}

func (c *Client) setSuccess() {
	c.mu.Lock()
	c.lastSuccessAt = time.Now()
	if !strings.HasPrefix(c.lastError, "shared files:") && !strings.HasPrefix(c.lastError, skippedPrefix) {
		c.lastError = ""
	}
	c.mu.Unlock()
}

func (c *Client) clearFileError() {
	c.mu.Lock()
	if strings.HasPrefix(c.lastError, "shared files:") {
		c.lastError = ""
	}
	c.mu.Unlock()
}

func (c *Client) closeWS() {
	c.wsMu.Lock()
	conn := c.ws
	c.ws = nil
	c.wsMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	c.mu.Lock()
	c.wsConnected = false
	c.mu.Unlock()
}

func (c *Client) setWS(conn *websocket.Conn) {
	c.wsMu.Lock()
	c.ws = conn
	c.wsMu.Unlock()
	c.mu.Lock()
	c.wsConnected = conn != nil
	c.mu.Unlock()
}

func authHeader(key string) http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+key)
	return h
}

func httpStatusError(op string, status int) error {
	return fmt.Errorf("%s: HTTP %d", op, status)
}

const syncPullHeadKey = "sync_pull_head"

func pushLocal(st *store.Store, box *cryptox.Box, base, key string, last *int64) error {
	ops, head, err := st.LocalChangesSince(*last, store.DefaultChangePage)
	if err != nil {
		return err
	}
	if len(ops) == 0 {
		*last = head
		return nil
	}
	out := make([]model.ChangeOp, 0, len(ops))
	for _, op := range ops {
		out = append(out, RewriteOp(box, op, true))
	}
	body, _ := json.Marshal(map[string]any{"ops": out})
	req, err := http.NewRequest(http.MethodPost, base+"/api/sync/push", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return rejectedPush{seq: ops[len(ops)-1].Seq}
	}
	if resp.StatusCode >= 300 {
		return httpStatusError("push", resp.StatusCode)
	}
	*last = ops[len(ops)-1].Seq
	return nil
}

func pullRemote(st *store.Store, box *cryptox.Box, base, key string) error {
	since := loadPullHead(st)
	for page := 0; page < 64; page++ {
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since=%d", base, since), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		var body struct {
			Ops  []model.ChangeOp `json:"ops"`
			Head int64            `json:"head"`
			More bool             `json:"more"`
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if resp.StatusCode >= 300 {
			return httpStatusError("pull", resp.StatusCode)
		}
		if err != nil {
			return err
		}
		if err := applyPulledOps(st, box, body.Ops); err != nil {
			return err
		}
		if body.Head > since {
			since = body.Head
		}
		if err := savePullHead(st, since); err != nil {
			return err
		}
		if !body.More || len(body.Ops) == 0 {
			return nil
		}
	}
	return nil
}

func applyPulledOps(st *store.Store, box *cryptox.Box, ops []model.ChangeOp) error {
	out := make([]model.ChangeOp, 0, len(ops))
	for _, op := range ops {
		out = append(out, RewriteOp(box, op, false))
	}
	return st.ApplyRemoteOps(out)
}

func pullSnapshot(st *store.Store, box *cryptox.Box, base, key string) error {
	req, err := http.NewRequest(http.MethodGet, base+"/api/sync/snapshot", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return httpStatusError("snapshot", resp.StatusCode)
	}
	var snap map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return err
	}
	return applyPulledOps(st, box, snapshotOps(snap))
}

func snapshotOps(snap map[string]any) []model.ChangeOp {
	var ops []model.ChangeOp
	folders := asMapSlice(snap["folders"])
	sort.SliceStable(folders, func(i, j int) bool {
		return folderDepth(folders[i], folders) < folderDepth(folders[j], folders)
	})
	for _, m := range folders {
		ops = append(ops, snapshotOp("folder", m))
	}
	for _, m := range asMapSlice(snap["identities"]) {
		ops = append(ops, snapshotOp("identity", m))
	}
	for _, m := range asMapSlice(snap["remotes"]) {
		ops = append(ops, snapshotOp("remote", m))
	}
	for _, m := range asMapSlice(snap["tags"]) {
		ops = append(ops, snapshotOp("tag", m))
	}
	for _, m := range asMapSlice(snap["hosts"]) {
		ops = append(ops, snapshotOp("host", m))
	}
	for _, m := range asMapSlice(snap["snippets"]) {
		ops = append(ops, snapshotOp("snippet", m))
	}
	for _, m := range asMapSlice(snap["known_hosts"]) {
		ops = append(ops, snapshotOp("known_host", m))
	}
	return ops
}

func snapshotOp(entity string, m map[string]any) model.ChangeOp {
	raw, _ := json.Marshal(m)
	id := fmt.Sprint(m["id"])
	updated, _ := m["updated_at"].(string)
	return model.ChangeOp{
		Entity:    entity,
		EntityID:  id,
		Op:        "upsert",
		UpdatedAt: updated,
		Origin:    "snapshot",
		Payload:   raw,
	}
}

func asMapSlice(v any) []map[string]any {
	switch t := v.(type) {
	case []map[string]any:
		return t
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, item := range t {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func folderDepth(f map[string]any, all []map[string]any) int {
	byID := map[string]map[string]any{}
	for _, x := range all {
		if id, ok := x["id"]; ok {
			byID[fmt.Sprint(id)] = x
		}
	}
	depth := 0
	cur, _ := f["parent_id"]
	seen := map[string]struct{}{}
	for cur != nil {
		id := fmt.Sprint(cur)
		if id == "" || id == "<nil>" {
			break
		}
		if _, ok := seen[id]; ok {
			break
		}
		seen[id] = struct{}{}
		parent, ok := byID[id]
		if !ok {
			break
		}
		depth++
		cur = parent["parent_id"]
	}
	return depth
}

func isHTTPStatus(err error, status int) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status))
}

func loadPullHead(st *store.Store) int64 {
	if st == nil {
		return 0
	}
	v, ok, err := st.Meta(syncPullHeadKey)
	if err != nil || !ok {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func savePullHead(st *store.Store, head int64) error {
	if st == nil {
		return nil
	}
	return st.SetMeta(syncPullHeadKey, strconv.FormatInt(head, 10))
}

func (c *Client) connectWS() {
	settings, err := c.st.LoadSettings()
	if err != nil || settings.SyncURL == "" {
		return
	}
	key, ok, _ := c.st.SyncAPIKey()
	if !ok || key == "" {
		return
	}
	box := c.boxFn()
	if box == nil {
		return
	}
	base := strings.TrimRight(settings.SyncURL, "/")
	u, err := url.Parse(base)
	if err != nil {
		c.setError(err)
		return
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/ws/sync"
	conn, _, err := websocket.DefaultDialer.Dial(u.String(), authHeader(key))
	if err != nil {
		return
	}
	c.setWS(conn)
	defer c.closeWS()
	since := loadPullHead(c.st)
	if err := conn.WriteJSON(map[string]any{"type": "hello", "since": since}); err != nil {
		c.setError(err)
		return
	}
	for {
		select {
		case <-c.stop:
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type string           `json:"type"`
			Ops  []model.ChangeOp `json:"ops"`
			Head int64            `json:"head"`
			More bool             `json:"more"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.Type == "ops" {
			if err := applyPulledOps(c.st, box, msg.Ops); err != nil {
				// Reconnect and ask again from the saved position.
				c.setError(err)
				return
			}
			if len(msg.Ops) > 0 {
				c.setSuccess()
			}
			if msg.More {
				_ = savePullHead(c.st, msg.Head)
				_ = conn.WriteJSON(map[string]any{"type": "poll"})
				continue
			}
		}
		if msg.Head > 0 {
			_ = savePullHead(c.st, msg.Head)
		}
		select {
		case <-c.stop:
			return
		case <-time.After(2 * time.Second):
		}
		if err := conn.WriteJSON(map[string]any{"type": "poll"}); err != nil {
			return
		}
	}
}
