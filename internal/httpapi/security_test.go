package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jdbnet/vantage/internal/auth"
	"github.com/jdbnet/vantage/internal/cryptox"
	"github.com/jdbnet/vantage/internal/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "vantage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestOperatorRoutesRefuseAPIKeys(t *testing.T) {
	st := testStore(t)
	_, key, err := st.CreateAPIKey("k", []string{"read:hosts"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{d: Deps{Store: st, Jar: auth.NewJar(nil, 0, false)}}
	run := func(scope string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		s.auth(scope, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })(rec, req)
		return rec.Code
	}
	if code := run(""); code != 403 {
		t.Fatalf("operator route: %d", code)
	}
	if code := run("read:hosts"); code != 200 {
		t.Fatalf("scoped route: %d", code)
	}
}

func TestSocketOrigin(t *testing.T) {
	jar := auth.NewJar(nil, 0, false)
	s := &Server{d: Deps{Store: testStore(t), Jar: jar, Mode: "daemon"}}
	tok, err := jar.Issue(httptest.NewRecorder(), "me")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		origin, query string
		want          bool
	}{
		{"", "", true},
		{"https://vantage.example", "", true},
		{"https://other.example", "", false},
		{"https://other.example", "?token=junk", false},
		{"https://other.example", "?token=" + tok, true},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, "http://vantage.example/ws/terminal"+c.query, nil)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if got := s.checkOrigin(req); got != c.want {
			t.Errorf("origin %q query %.12q: got %v", c.origin, c.query, got)
		}
	}
}

func TestBlankInlinePasswordIsKept(t *testing.T) {
	box := cryptox.Open(make([]byte, 32))
	s := &Server{}
	first, err := s.hostWriteFromBody(box, map[string]any{
		"label": "a", "hostname": "h", "use_inline_identity": true,
		"auth_type": "password", "ssh_username": "root", "password": "hunter2",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	cur := store.HostRecord{InlineAuthType: first.InlineAuthType, InlineBlob: first.InlineBlob}
	body := map[string]any{
		"label": "renamed", "hostname": "h", "use_inline_identity": true,
		"auth_type": "password", "ssh_username": "root", "password": "",
	}
	fillInlineSecret(box, body, cur)
	if body["password"] != "hunter2" {
		t.Fatalf("password %q", body["password"])
	}
}

func TestTransferNeverOverwritesItself(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{transfers: newTransferBook()}
	job, err := s.transfers.start(s, []fileEnd{{System: "local", Path: p}}, fileEnd{System: "local", Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, job.ID, "waiting")
	if err := s.transfers.resolve(job.ID, "overwrite", false); err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, job.ID, "done")
	if got, _ := os.ReadFile(p); string(got) != "data" {
		t.Fatalf("file now %q", got)
	}
}

func TestFolderCannotContainItself(t *testing.T) {
	st := testStore(t)
	a, _ := st.CreateFolder("a", nil)
	b, _ := st.CreateFolder("b", &a)
	if err := st.UpdateFolder(a, "", &b, true); err == nil {
		t.Fatal("cycle accepted")
	}
	if err := st.UpdateFolder(b, "", nil, true); err != nil {
		t.Fatal(err)
	}
}

func TestStreamedPagesAreSandboxed(t *testing.T) {
	for name, sandboxed := range map[string]bool{"x.html": true, "x.svg": true, "x.pdf": false, "x.png": false} {
		rec := httptest.NewRecorder()
		setFileType(rec, contentTypeName(name))
		if got := rec.Header().Get("Content-Security-Policy") == "sandbox"; got != sandboxed {
			t.Errorf("%s: sandboxed=%v", name, got)
		}
	}
}
