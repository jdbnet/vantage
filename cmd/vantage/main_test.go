package main

import (
	"path/filepath"
	"testing"
)

func TestHasDevFlag(t *testing.T) {
	if !hasDevFlag([]string{"--dev"}) || !hasDevFlag([]string{"-dev"}) {
		t.Fatal("expected dev flag")
	}
	if hasDevFlag(nil) || hasDevFlag([]string{"--data"}) {
		t.Fatal("unexpected dev flag")
	}
}

func TestDesktopDataDirEnv(t *testing.T) {
	want := filepath.Join(t.TempDir(), "custom")
	t.Setenv("VANTAGE_DATA_DIR", want)
	if got := desktopDataDir(); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}
