package httpapi

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jdbnet/vantage/internal/explorer"
)

func TestReceiveUploadLocal(t *testing.T) {
	s := &Server{}
	data := bytes.Repeat([]byte("vantage!"), 40000)
	dir := t.TempDir()

	rec := httptest.NewRecorder()
	s.receiveUpload(rec, uploadRequest(dir, data, true, 0), fileEnd{System: "local"})
	got, err := os.ReadFile(filepath.Join(dir, "a.bin"))
	if rec.Code != 200 || err != nil || !bytes.Equal(got, data) {
		t.Fatalf("upload: %d %s %v", rec.Code, rec.Body, err)
	}

	// The folder has to be known before the file is read.
	other := t.TempDir()
	rec = httptest.NewRecorder()
	s.receiveUpload(rec, uploadRequest(other, data, false, 0), fileEnd{System: "local"})
	if rec.Code != 400 {
		t.Fatalf("path after file: %d %s", rec.Code, rec.Body)
	}

	// A cut-off upload leaves nothing behind.
	rec = httptest.NewRecorder()
	s.receiveUpload(rec, uploadRequest(other, data, true, 2000), fileEnd{System: "local"})
	if _, err := os.Stat(filepath.Join(other, "a.bin")); rec.Code == 200 || !os.IsNotExist(err) {
		t.Fatalf("cut upload: %d %v", rec.Code, err)
	}
}

func TestReceiveUploadRemote(t *testing.T) {
	dir := t.TempDir()
	s := &Server{openHook: func(fileEnd, bool) (explorer.Explorer, func(), error) {
		return explorer.NewLocal(), func() {}, nil
	}}
	rec := httptest.NewRecorder()
	s.receiveUpload(rec, uploadRequest(dir, []byte("hello"), true, 0), fileEnd{System: "remote", ConnID: "r1"})
	got, err := os.ReadFile(filepath.Join(dir, "a.bin"))
	if rec.Code != 200 || err != nil || string(got) != "hello" {
		t.Fatalf("upload: %d %s %v", rec.Code, rec.Body, err)
	}
}

func TestUploadPaths(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/local/upload": true, "/api/remotes/x/upload": true, "/api/sftp/x/upload": true,
		"/api/shared/x/upload": true, "/api/local/remove": false, "/api/remotes/x/list": false,
	} {
		if isUploadPath(p) != want {
			t.Errorf("isUploadPath(%q) = %v", p, !want)
		}
	}
}
