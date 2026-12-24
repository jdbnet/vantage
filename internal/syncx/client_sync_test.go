package syncx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jdbnet/vantage/internal/cryptox"
	"github.com/jdbnet/vantage/internal/model"
	"github.com/jdbnet/vantage/internal/store"
)

func syncStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "vantage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// A change made while the client is already in step with the server has to
// reach it within a couple of cycles.
func TestLocalChangeReachesServerWhileConnected(t *testing.T) {
	server := syncStore(t)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sync/push", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Ops []model.ChangeOp `json:"ops"`
		}
		err := json.NewDecoder(r.Body).Decode(&body)
		if err == nil {
			err = server.ApplyRemoteOps(body.Ops)
		}
		if err != nil {
			http.Error(w, err.Error(), 422)
		}
	})
	mux.HandleFunc("GET /api/sync/changes", func(w http.ResponseWriter, r *http.Request) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		ops, head, err := server.ChangesSinceLimit(since, store.DefaultChangePage)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ops": ops, "head": head})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := syncStore(t)
	if err := client.SaveSettings(map[string]string{"sync_url": srv.URL, "sync_api_key": "k"}); err != nil {
		t.Fatal(err)
	}
	dek, err := cryptox.NewDEK()
	if err != nil {
		t.Fatal(err)
	}
	box := cryptox.Open(dek)
	c := StartClient(client, func() *cryptox.Box { return box }, t.TempDir())
	t.Cleanup(c.Stop)

	waitFor(t, func() bool { return c.Status().Connected })
	if _, err := client.CreateSnippet("late", "uptime"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		items, err := server.ListSnippets()
		return err == nil && len(items) == 1
	})
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

func TestSharedFilesEditedSideWinsAndConflictsAreKept(t *testing.T) {
	remote := t.TempDir()
	srv := httptest.NewServer(sharedFileStub(remote))
	t.Cleanup(srv.Close)
	st := syncStore(t)
	local := t.TempDir()

	write := func(dir, body string, age time.Duration) {
		t.Helper()
		p := filepath.Join(dir, "doc.txt")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	run := func() {
		t.Helper()
		if err := reconcileSharedFiles(st, local, srv.URL, "k"); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		b, _ := os.ReadFile(p)
		return string(b)
	}

	write(local, "first", time.Minute)
	run()

	// An edit that carries an older timestamp, as an unzipped file does.
	write(remote, "from the server", time.Hour)
	run()
	if got := read(filepath.Join(local, "doc.txt")); got != "from the server" {
		t.Fatalf("local = %q", got)
	}

	write(local, "local edit", 30*time.Second)
	write(remote, "remote edit!", 20*time.Second)
	run()
	if got := read(filepath.Join(local, "doc.txt")); got != "remote edit!" {
		t.Fatalf("newer copy should keep the name, got %q", got)
	}
	copies, _ := filepath.Glob(filepath.Join(local, "doc (conflict *).txt"))
	if len(copies) != 1 || read(copies[0]) != "local edit" {
		t.Fatalf("older copy was not kept: %v", copies)
	}
}
