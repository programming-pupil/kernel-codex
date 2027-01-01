package session

import (
	"path/filepath"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/imagegen"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// TestOwnPicturesSeen: what was drawn in a session its model may look at again, though no line is about it; not what
// was drawn in another, and not once a line shuts it.
func TestOwnPicturesSeen(t *testing.T) {
	drawn := imagegen.Config{Dir: whereis.Real(t.TempDir())}
	for _, id := range []string{"s1", "s2"} {
		if _, err := drawn.Save(id, "c1", []byte("\x89PNG\r\n\x1a\n")); err != nil {
			t.Fatal(err)
		}
	}
	for _, shut := range []bool{false, true} {
		table := map[string]any{access.Workspace: "write"}
		if shut {
			table[drawn.Dir] = "deny"
		}
		files, _, err := access.ReadFiles(table)
		if err != nil {
			t.Fatal(err)
		}
		c := &Config{Cwd: t.TempDir(), ImageGen: drawn, Permissions: &door.Permissions{Profile: access.Profile{Files: files}}}
		c.Engine.Tools = tools.MustRegistry(tools.ViewImage(nil)).Specs()
		for _, id := range []string{"s1", "s2"} {
			all, err := filepath.Glob(filepath.Join(drawn.SessionDir(id), "*"))
			if err != nil || len(all) != 1 {
				t.Fatal(all, err)
			}
			if got, want := c.seesAgain("s1", all[0]), id == "s1" && !shut; got != want {
				t.Errorf("a picture of %s, shut %v: %v", id, shut, got)
			}
		}
	}
}
