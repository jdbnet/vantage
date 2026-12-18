package httpapi

import (
	"bytes"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/pkg/sftp"
)

func pipeSFTP(t *testing.T) *sftp.Client {
	t.Helper()
	a, b := net.Pipe()
	srv, err := sftp.NewServer(b)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	c, err := sftp.NewClientPipe(a, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(); _ = c.Close() })
	return c
}

func uploadRequest(dir string, data []byte, pathFirst bool, cut int) *http.Request {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if pathFirst {
		_ = mw.WriteField("path", dir)
	}
	fw, _ := mw.CreateFormFile("file", "a.bin")
	_, _ = fw.Write(data)
	if !pathFirst {
		_ = mw.WriteField("path", dir)
	}
	_ = mw.Close()
	body := buf.Bytes()
	req := httptest.NewRequest(http.MethodPost, "/upload", io.NopCloser(bytes.NewReader(body[:len(body)-cut])))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestReceiveSFTPUpload(t *testing.T) {
	c := pipeSFTP(t)
	data := bytes.Repeat([]byte("vantage!"), 40000)
	for _, pathFirst := range []bool{true, false} {
		dir := t.TempDir()
		rec := httptest.NewRecorder()
		receiveSFTPUpload(rec, uploadRequest(dir, data, pathFirst, 0), c)
		if rec.Code != 200 {
			t.Fatalf("pathFirst=%v: %d %s", pathFirst, rec.Code, rec.Body)
		}
		got, err := os.ReadFile(filepath.Join(dir, "a.bin"))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("pathFirst=%v: %d bytes, %v", pathFirst, len(got), err)
		}
	}
}

func TestReceiveSFTPUploadCutShort(t *testing.T) {
	c := pipeSFTP(t)
	dir := t.TempDir()
	rec := httptest.NewRecorder()
	receiveSFTPUpload(rec, uploadRequest(dir, bytes.Repeat([]byte("x"), 200000), true, 100000), c)
	if rec.Code == 200 {
		t.Fatal("truncated upload accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "a.bin")); !os.IsNotExist(err) {
		t.Fatalf("partial file left behind: %v", err)
	}
}
