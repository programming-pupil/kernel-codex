package patch

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tree is the files under dir, by path, and what is in them; a directory
// is a path that ends in "/".
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			got[filepath.ToSlash(name)+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		got[filepath.ToSlash(name)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// run runs a patch in dir, a directory of the test's own, after making
// sure that it writes nowhere else.
func run(t *testing.T, dir, text string) (string, error) {
	t.Helper()
	inside(t, dir, text)
	return Run(t.Context(), dir, text)
}

func inside(t *testing.T, dir, text string) {
	t.Helper()
	p, err := Parse(text)
	if err != nil {
		return
	}
	pl, err := p.Plan(dir)
	if err != nil {
		return
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range pl.Paths() {
		if !strings.HasPrefix(path, real+string(filepath.Separator)) {
			t.Fatalf("the patch would write %s, outside %s", path, real)
		}
	}
}

// Codex's own scenarios (testdata/README.md): the files before, a patch,
// the files after.
func TestScenarios(t *testing.T) {
	dirs, err := filepath.Glob("testdata/scenarios/[0-9]*")
	if err != nil || len(dirs) != 25 {
		t.Fatalf("%d scenarios, want 25 (%v)", len(dirs), err)
	}
	for _, scenario := range dirs {
		name := filepath.Base(scenario)
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(scenario, "input")
			if _, err := os.Stat(input); err == nil {
				if err := os.CopyFS(dir, os.DirFS(input)); err != nil {
					t.Fatal(err)
				}
			}
			want := tree(t, filepath.Join(scenario, "expected"))
			if name == "015_failure_after_partial_success_leaves_changes" {
				// The patch adds created.txt, then updates a file that is
				// not there. Codex's apply_patch command, which the
				// scenarios run, works out one file at a time, and leaves
				// created.txt behind. kcodex works out all of them first,
				// and changes nothing.
				want = tree(t, dir)
			}
			text, err := os.ReadFile(filepath.Join(scenario, "patch.txt"))
			if err != nil {
				t.Fatal(err)
			}
			out, err := run(t, dir, string(text))
			t.Logf("%s%v", out, err)
			if got := tree(t, dir); !maps.Equal(got, want) {
				t.Errorf("files after:\n got %q\nwant %q", got, want)
			}
			refused := strings.Contains(name, "reject") || strings.Contains(name, "fail") || strings.Contains(name, "requires")
			if refused != (err != nil) {
				t.Errorf("error %v, want one: %t", err, refused)
			}
		})
	}
}
