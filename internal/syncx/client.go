package syncx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jdbnet/vantage/internal/cryptox"
	"github.com/jdbnet/vantage/internal/model"
	"github.com/jdbnet/vantage/internal/store"
)

type Status struct {
	Enabled       bool    `json:"enabled"`
	Configured    bool    `json:"configured"`
	VaultLocked   bool    `json:"vault_locked"`
	Connected     bool    `json:"connected"`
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
	resync        bool
	configured    bool
	vaultLocked   bool
	connected     bool
	lastSuccessAt time.Time
	lastError     string
	lastErrorAt   time.Time

	needSnapshot bool
	pushRejects  int
	pullRejects  int
}

func StartClient(st *store.Store, boxFn func() *cryptox.Box, dataDir string) *Client {
	c := &Client{
		st:       st,
		boxFn:    boxFn,
		dataDir:  dataDir,
		stop:     make(chan struct{}),
		kick:     make(chan struct{}, 1),
		fileKick: make(chan struct{}, 1),
	}
	go c.loop()
	go c.fileLoop()
	return c
}

func (c *Client) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	c.stopped = true
	close(c.stop)
}

// Kick asks for a full resync. The sync loop does the reset itself, so a cycle
// that is already running cannot overwrite it.
func (c *Client) Kick() {
	c.mu.Lock()
	c.resync = true
	c.lastError = ""
	c.mu.Unlock()
	select {
	case c.kick <- struct{}{}:
	default:
	}
	select {
	case c.fileKick <- struct{}{}:
	default:
	}
}

func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := Status{
		Enabled:     true,
		Configured:  c.configured,
		VaultLocked: c.vaultLocked,
		Connected:   c.connected,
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

const (
	syncInterval = 2 * time.Second
	// While the server cannot be reached, retries slow down to this.
	syncMaxBackoff = 20 * time.Second
)

func (c *Client) loop() {
	wait := syncInterval
	for {
		select {
		case <-c.stop:
			return
		default:
		}
		if c.pushPull() {
			wait = syncInterval
		} else if wait = wait * 2; wait > syncMaxBackoff {
			wait = syncMaxBackoff
		}
		select {
		case <-c.stop:
			return
		case <-c.kick:
			wait = syncInterval
		case <-time.After(wait):
		}
	}
}

// pushPull sends local changes and fetches remote ones. It reports false when
// the server could not be reached or refused, so the caller can back off.
func (c *Client) pushPull() bool {
	settings, err := c.st.LoadSettings()
	if err != nil || settings.SyncURL == "" {
		c.setIdle(false, false)
		return true
	}
	key, ok, _ := c.st.SyncAPIKey()
	if !ok || key == "" {
		c.setIdle(false, false)
		return true
	}
	box := c.boxFn()
	if box == nil {
		c.setIdle(true, true)
		return true
	}
	c.setIdle(true, false)
	base := strings.TrimRight(settings.SyncURL, "/")

	c.mu.Lock()
	if c.resync {
		c.resync, c.needSnapshot = false, true
		c.pushRejects, c.pullRejects = 0, 0
		_ = c.st.SetMeta(syncPushHeadKey, "0")
		_ = c.st.SetMeta(syncPullHeadKey, "0")
	}
	wantSnapshot := c.needSnapshot
	c.mu.Unlock()

	pushed := c.push(box, base, key)
	if wantSnapshot {
		if err := pullSnapshot(c.st, box, base, key); err != nil && !isHTTPStatus(err, 404) {
			c.fail(fmt.Errorf("sync snapshot: %w", err))
		}
		c.mu.Lock()
		c.needSnapshot = false
		c.mu.Unlock()
	}
	if !c.pull(box, base, key) || !pushed {
		return false
	}
	c.setSuccess()
	return true
}

// A batch that cannot be applied is retried, then passed over so that later
// changes still sync.
const maxRejects = 5

const skippedPrefix = "sync skipped changes:"

type rejectedPush struct {
	seq int64
}

func (e rejectedPush) Error() string { return "push: the server could not apply every change" }

func (c *Client) push(box *cryptox.Box, base, key string) bool {
	err := pushLocal(c.st, box, base, key)
	if err == nil {
		c.mu.Lock()
		c.pushRejects = 0
		c.mu.Unlock()
		return true
	}
	var rejected rejectedPush
	if errors.As(err, &rejected) {
		c.mu.Lock()
		c.pushRejects++
		skip := c.pushRejects >= maxRejects
		if skip {
			c.pushRejects = 0
		}
		c.mu.Unlock()
		if skip {
			_ = savePushHead(c.st, rejected.seq)
			err = fmt.Errorf("%s the server rejected some; use Resync to try again", skippedPrefix)
		}
	}
	c.fail(err)
	return false
}

func (c *Client) pull(box *cryptox.Box, base, key string) bool {
	head, err := pullRemote(c.st, box, base, key)
	if err == nil {
		c.mu.Lock()
		c.pullRejects = 0
		c.mu.Unlock()
		return true
	}
	var rejected rejectedPull
	if errors.As(err, &rejected) {
		c.mu.Lock()
		c.pullRejects++
		skip := c.pullRejects >= maxRejects
		if skip {
			c.pullRejects = 0
		}
		c.mu.Unlock()
		if skip {
			_ = savePullHead(c.st, head)
			err = fmt.Errorf("%s some changes from the server could not be applied; use Resync to try again", skippedPrefix)
		}
	}
	c.fail(err)
	return false
}

// fail records an error, logging it only when it differs from the last one so
// that an unreachable server does not fill the log.
func (c *Client) fail(err error) {
	c.mu.Lock()
	c.connected = false
	repeat := c.lastError == err.Error()
	c.mu.Unlock()
	if !repeat {
		log.Printf("sync: %v", err)
	}
	c.setError(err)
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
	c.connected = true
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

func httpStatusError(op string, status int) error {
	return fmt.Errorf("%s: HTTP %d", op, status)
}

// apiHTTP bounds sync requests so a stalled server cannot stop syncing for good.
var apiHTTP = &http.Client{Timeout: 2 * time.Minute}

const (
	syncPullHeadKey = "sync_pull_head"
	syncPushHeadKey = "sync_push_head"
)

// pushLocal sends every change made on this replica since the last push. They go
// in one request so that a change never arrives ahead of the row it refers to.
func pushLocal(st *store.Store, box *cryptox.Box, base, key string) error {
	since := loadHead(st, syncPushHeadKey)
	var ops []model.ChangeOp
	head := since
	for {
		page, next, err := st.LocalChangesSince(head, store.DefaultChangePage)
		if err != nil {
			return err
		}
		head = next
		ops = append(ops, page...)
		if len(page) < store.DefaultChangePage {
			break
		}
	}
	if len(ops) == 0 {
		if head == since {
			return nil
		}
		return savePushHead(st, head)
	}
	out := make([]model.ChangeOp, 0, len(ops))
	for _, op := range ops {
		out = append(out, RewriteOp(box, op, true))
	}
	body, err := json.Marshal(map[string]any{"ops": out})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, base+"/api/sync/push", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := apiHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	last := ops[len(ops)-1].Seq
	if resp.StatusCode == http.StatusUnprocessableEntity {
		return rejectedPush{seq: last}
	}
	if resp.StatusCode >= 300 {
		return httpStatusError("push", resp.StatusCode)
	}
	return savePushHead(st, last)
}

type rejectedPull struct {
	err error
}

func (e rejectedPull) Error() string { return "pull: " + e.err.Error() }

// pullRemote fetches every outstanding page before applying any of them, so that
// a row on a later page can satisfy a reference from an earlier one. It returns
// the position reached.
func pullRemote(st *store.Store, box *cryptox.Box, base, key string) (int64, error) {
	saved := loadHead(st, syncPullHeadKey)
	since := saved
	var ops []model.ChangeOp
	for page := 0; page < 64; page++ {
		req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/sync/changes?since=%d", base, since), nil)
		if err != nil {
			return since, err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := apiHTTP.Do(req)
		if err != nil {
			return since, err
		}
		var body struct {
			Ops  []model.ChangeOp `json:"ops"`
			Head int64            `json:"head"`
			More bool             `json:"more"`
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if resp.StatusCode >= 300 {
			return since, httpStatusError("pull", resp.StatusCode)
		}
		if err != nil {
			return since, err
		}
		ops = append(ops, body.Ops...)
		if body.Head > since {
			since = body.Head
		}
		if !body.More || len(body.Ops) == 0 {
			break
		}
	}
	if len(ops) > 0 {
		if err := applyPulledOps(st, box, ops); err != nil {
			return since, rejectedPull{err}
		}
	}
	if since == saved {
		return since, nil
	}
	return since, savePullHead(st, since)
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
	resp, err := apiHTTP.Do(req)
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

func loadHead(st *store.Store, key string) int64 {
	v, ok, err := st.Meta(key)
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
	return st.SetMeta(syncPullHeadKey, strconv.FormatInt(head, 10))
}

func savePushHead(st *store.Store, head int64) error {
	return st.SetMeta(syncPushHeadKey, strconv.FormatInt(head, 10))
}
