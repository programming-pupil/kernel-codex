package whereis_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/whereis"
)

// TestDouble: on a disk that tells Docs from docs, as those of Linux do, each of the two has a double, and so has what is
// in them; on one that does not, as most of a Mac, there is one folder, and it has none.
func TestDouble(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Docs", "alone", "密", "a/Éa"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	two := os.Mkdir(filepath.Join(dir, "docs"), 0o700) == nil
	if two != (os.Mkdir(filepath.Join(dir, "a", "éa"), 0o700) == nil) {
		t.Fatal("it tells some letters, and not others")
	}
	known := map[string]bool{}
	for name, want := range map[string]bool{"Docs": two, "docs": two, "docs/a.md": two, "DOCS": two, "a/éa": two, "a": false, "alone": false, "alone/no": false, "no": false, "密": false, ".": false} {
		for range 2 { // and as it was known before
			if got := whereis.Double(filepath.Join(dir, name), known); got != want {
				t.Errorf("%s: %v, want %v", name, got, want)
			}
		}
	}
}
