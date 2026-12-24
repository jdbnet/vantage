package guacx

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wwt/guac"
)

// A guacd that loses its own race never mentions the drive, so ProbeDrive has
// to notice and start a new session.
func TestProbeDriveRetriesUnannouncedDrive(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var sessions atomic.Int32
	serve := func(conn net.Conn) {
		defer conn.Close()
		announce := sessions.Add(1) > 1
		stream := guac.NewStream(conn, 5*time.Second)
		send := func(opcode string, args ...string) {
			_, _ = stream.Write(guac.NewInstruction(opcode, args...).Byte())
		}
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
				if announce {
					send("filesystem", "0", "Vantage")
				}
			case "get":
				send("body", "0", "0", "application/vnd.glyptodon.guacamole.stream-index+json", "/")
				send("blob", "0", "e30=") // {}
				send("end", "0")
			}
		}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()

	report, err := ProbeDrive(ln.Addr().String(), "/shared", "probe", "reply", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Listed || report.SeesProbe || sessions.Load() != 2 {
		t.Fatalf("report %+v after %d sessions", report, sessions.Load())
	}
}
