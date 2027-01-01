package door

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// TestNoEndOfFiles: there are too many to look at all of them, or it takes too long. That nothing was found then does
// not say that there is nothing.
func TestNoEndOfFiles(t *testing.T) {
	dir := t.TempDir()
	for i := range 300 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.txt", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, _, err := access.ReadFiles(map[string]any{access.Workspace: map[string]any{".": "write", "**/*.env": "deny"}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(access.Profile{Files: files}, Setting{Roots: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := whereis.Of(dir)
	if err != nil {
		t.Fatal(err)
	}
	var s search
	for _, e := range d.Table() {
		if e.Glob != nil {
			s.globs, s.line = append(s.globs, e), e.Line
		}
	}
	for _, tt := range []struct {
		name  string
		seen  int
		until time.Duration
		ends  bool
	}{{"all of them", 0, time.Hour, true}, {"too many", mostFiles - 200, time.Hour, false}, {"too long", 0, -time.Second, false}} {
		s.seen, s.until = tt.seen, time.Now().Add(tt.until)
		if h := s.in(p); (h == nil) != tt.ends || h != nil && (h.Path != "" || h.Line != s.line) {
			t.Errorf("%s: %+v", tt.name, h)
		}
	}
}
