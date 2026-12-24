package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jdbnet/vantage/internal/model"
)

func fixesStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "vantage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestJumpHostCannotBeDeletedOrLooped(t *testing.T) {
	st := fixesStore(t)
	a, err := st.CreateHost(HostWrite{Label: "a", Hostname: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateHost(HostWrite{Label: "b", Hostname: "b", JumpHostID: &a})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteHost(a); !errors.Is(err, ErrConflict) {
		t.Fatalf("delete of a jump host: got %v, want conflict", err)
	}
	if err := st.UpdateHost(a, HostWrite{JumpHostID: &b}); err == nil {
		t.Fatal("a jump host loop was accepted")
	}
	if err := st.DeleteHost(b); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteHost(a); err != nil {
		t.Fatalf("delete once unused: %v", err)
	}
}

func TestRemoteFolderDeleteKeepsContentsVisible(t *testing.T) {
	st := fixesStore(t)
	folder, err := st.CreateFolder("f", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateHost(HostWrite{Label: "a", Hostname: "a", FolderID: &folder}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateFolder("child", &folder); err != nil {
		t.Fatal(err)
	}
	err = st.ApplyRemoteOp(model.ChangeOp{
		Entity: "folder", EntityID: folder, Op: "delete",
		UpdatedAt: "2999-01-01T00:00:00Z", Origin: "other", Payload: []byte(`{"id":"` + folder + `"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.Browse(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hosts) != 1 || len(res.Folders) != 1 {
		t.Fatalf("got %d hosts and %d folders at the top level, want 1 and 1", len(res.Hosts), len(res.Folders))
	}
}
