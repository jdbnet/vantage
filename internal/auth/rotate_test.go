package auth

import (
	"net/http/httptest"
	"testing"
)

func TestRotateEndsEarlierSessions(t *testing.T) {
	j := NewJar(nil, 0, false)
	var saved []byte
	j.OnRotate(func(secret []byte) error { saved = secret; return nil })
	old, err := j.Issue(httptest.NewRecorder(), "op")
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Rotate(); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Parse(old); err == nil {
		t.Fatal("a session from before the rotation was accepted")
	}
	fresh, err := j.Issue(httptest.NewRecorder(), "op")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewJar(saved, 0, false).Parse(fresh); err != nil {
		t.Fatalf("the saved secret does not verify new sessions: %v", err)
	}
}
