package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wwt/guac"

	"github.com/jdbnet/vantage/internal/store"
)

// fakeGuacd speaks just enough of the protocol for the settings checks. Its
// drive is the folder named by driveDir, whatever drive-path it is sent.
func fakeGuacd(t *testing.T, driveDir string, replyMode os.FileMode) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakeGuacd(conn, driveDir, replyMode)
		}
	}()
	return ln.Addr().String()
}

func serveFakeGuacd(conn net.Conn, driveDir string, replyMode os.FileMode) {
	defer conn.Close()
	stream := guac.NewStream(conn, 5*time.Second)
	send := func(opcode string, args ...string) {
		_, _ = stream.Write(guac.NewInstruction(opcode, args...).Byte())
	}
	listing := "application/vnd.glyptodon.guacamole.stream-index+json"
	var reply *os.File
	for {
		ins, err := guac.ReadOne(stream)
		if err != nil {
			return
		}
		switch ins.Opcode {
		case "select":
			send("args", "VERSION_1_5_0", "hostname")
		case "connect":
			send("ready", "$test")
			send("filesystem", "0", "Vantage")
		case "get":
			send("body", "0", "0", listing, "/")
		case "ack":
			index := map[string]string{}
			entries, _ := os.ReadDir(driveDir)
			for _, e := range entries {
				index["/"+e.Name()] = "text/plain"
			}
			b, _ := json.Marshal(index)
			send("blob", "0", base64.StdEncoding.EncodeToString(b))
			send("end", "0")
			// Only one blob is sent; ignore the ack that follows it.
			for {
				next, err := guac.ReadOne(stream)
				if err != nil {
					return
				}
				if next.Opcode == "put" {
					name := filepath.Base(next.Args[3])
					reply, err = os.OpenFile(filepath.Join(driveDir, name), os.O_CREATE|os.O_WRONLY, 0o666)
					if err != nil {
						send("ack", "1", "denied", "771")
						continue
					}
					send("ack", "1", "OK", "0")
				}
				if next.Opcode == "blob" {
					data, _ := base64.StdEncoding.DecodeString(next.Args[1])
					_, _ = reply.Write(data)
					_ = reply.Close()
					_ = os.Chmod(reply.Name(), replyMode)
					send("ack", "1", "OK", "0")
				}
				if next.Opcode == "disconnect" {
					return
				}
			}
		}
	}
}

func checkServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "vantage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Server{d: Deps{Store: st, DataDir: dir, Mode: "server"}}, filepath.Join(dir, "shared")
}

func runCheck(t *testing.T, h http.HandlerFunc, body string) checkReport {
	t.Helper()
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var report checkReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func statusOf(report checkReport, id string) checkStatus {
	for _, c := range report.Checks {
		if c.ID == id {
			return c.Status
		}
	}
	return ""
}

func TestCheckGuacd(t *testing.T) {
	s, _ := checkServer(t)
	addr := fakeGuacd(t, t.TempDir(), 0o666)
	got := runCheck(t, s.handleTestGuacd, `{"guacd_addr":"`+addr+`"}`)
	if !got.OK || statusOf(got, "rdp") != checkPass || statusOf(got, "vnc") != checkPass {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{`{"guacd_addr":""}`, `{"guacd_addr":"127.0.0.1:1"}`} {
		if got := runCheck(t, s.handleTestGuacd, bad); got.OK {
			t.Fatalf("%s passed: %+v", bad, got)
		}
	}
}

func TestCheckShared(t *testing.T) {
	s, shared := checkServer(t)
	body := func(addr string) string { return `{"guacd_addr":"` + addr + `"}` }

	got := runCheck(t, s.handleTestShared, body(fakeGuacd(t, shared, 0o666)))
	if !got.OK || statusOf(got, "drive") != checkPass || statusOf(got, "guest-write") != checkPass {
		t.Fatalf("%+v", got)
	}
	if left, _ := os.ReadDir(shared); len(left) != 0 {
		t.Fatalf("check left files behind: %v", left)
	}

	got = runCheck(t, s.handleTestShared, body(fakeGuacd(t, t.TempDir(), 0o666)))
	if got.OK || statusOf(got, "drive") != checkFail {
		t.Fatalf("a different folder passed: %+v", got)
	}

	if os.Getuid() != 0 {
		got = runCheck(t, s.handleTestShared, body(fakeGuacd(t, shared, 0)))
		if got.OK || statusOf(got, "guest-write") != checkFail {
			t.Fatalf("an unreadable file passed: %+v", got)
		}
	}
}

func TestCheckSharedLeavesTypedPathAlone(t *testing.T) {
	s, _ := checkServer(t)
	typed := filepath.Join(t.TempDir(), "not-yet")
	got := runCheck(t, s.handleTestShared, `{"shared_files_dir":"`+typed+`"}`)
	if got.OK || statusOf(got, "folder") != checkFail {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(typed); !os.IsNotExist(err) {
		t.Fatalf("the check created %s", typed)
	}
}
