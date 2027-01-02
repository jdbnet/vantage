package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/jdbnet/vantage/internal/model"
)

func TestActivityMarkMovesWithConnections(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "vantage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	id, err := s.CreateHost(HostWrite{Label: "box", Hostname: "box.test", Port: 22, Protocol: model.ProtocolSSH})
	if err != nil {
		t.Fatal(err)
	}
	last := ""
	moved := func(step string) {
		t.Helper()
		mark, err := s.ActivityMark()
		if err != nil {
			t.Fatal(err)
		}
		if mark == last {
			t.Fatalf("%s: mark did not move from %q", step, mark)
		}
		last = mark
	}
	moved("start")

	if err := s.TouchHostConnected(id); err != nil {
		t.Fatal(err)
	}
	moved("host connected")

	audit, err := s.InsertAudit(model.Host{ID: id, Label: "box"})
	if err != nil {
		t.Fatal(err)
	}
	moved("session started")

	if err := s.FinishAudit(audit, time.Now()); err != nil {
		t.Fatal(err)
	}
	moved("session ended")
}
