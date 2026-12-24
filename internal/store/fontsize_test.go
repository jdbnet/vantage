package store

import (
	"path/filepath"
	"testing"
)

func TestTerminalFontSizeIsClamped(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "vantage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for in, want := range map[string]int{"2": 10, "14": 14, "99": 24} {
		if err := s.SaveSettings(map[string]string{"terminal_font_size": in}); err != nil {
			t.Fatal(err)
		}
		if st, _ := s.LoadSettings(); st.TerminalFontSize != want {
			t.Fatalf("%s saved as %d, want %d", in, st.TerminalFontSize, want)
		}
	}
	// A value stored before there were limits is brought inside them.
	if err := s.SetMeta("terminal_font_size", "40"); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.LoadSettings(); st.TerminalFontSize != 24 {
		t.Fatalf("old value read as %d", st.TerminalFontSize)
	}
	if err := s.SaveSettings(map[string]string{"terminal_font_size": "big"}); err == nil {
		t.Fatal("a size that is not a number was saved")
	}
}
