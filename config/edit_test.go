package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEditText: each edit changes its key's statement, or adds one where it
// belongs; every other byte stays, comments, blank lines and order too.
func TestEditText(t *testing.T) {
	for _, c := range []struct {
		name, before string
		edits        []Edit
		after        string
	}{{
		name:   "a value, in place",
		before: "# mine\nmodel  =  \"gpt-6-mini\"   # the cheap one\n[tui]\ntheme = \"dark\"\n",
		edits:  []Edit{{[]string{"model"}, "gpt-6.2-astra"}},
		after:  "# mine\nmodel  =  \"gpt-6.2-astra\"   # the cheap one\n[tui]\ntheme = \"dark\"\n",
	}, {
		name:   "a key of the root, after the root's last, ahead of the tables",
		before: "model = \"gpt-6-mini\"\n\n# looks\n[tui]\ntheme = \"dark\"\n",
		edits:  []Edit{{[]string{"model_reasoning_effort"}, "high"}},
		after:  "model = \"gpt-6-mini\"\nmodel_reasoning_effort = \"high\"\n\n# looks\n[tui]\ntheme = \"dark\"\n",
	}, {
		name:   "a key of the root, which has none: ahead of the first table and its comments",
		before: "# looks\n[tui]\ntheme = \"dark\"\n",
		edits:  []Edit{{[]string{"model"}, "gpt-6-mini"}},
		after:  "model = \"gpt-6-mini\"\n\n# looks\n[tui]\ntheme = \"dark\"\n",
	}, {
		name:   "a key of a table, after its last key, not its trailing comments",
		before: "[features]\ninstant_interrupt = true # Lesson 14\n\n# looks\n[tui]\ntheme = \"dark\"\n",
		edits:  []Edit{{[]string{"features", "unbounded_connection_retries"}, false}},
		after:  "[features]\ninstant_interrupt = true # Lesson 14\nunbounded_connection_retries = false\n\n# looks\n[tui]\ntheme = \"dark\"\n",
	}, {
		name:   "no such table: a new one, at the end",
		before: "model = \"gpt-6-mini\"",
		edits:  []Edit{{[]string{"features", "instant_interrupt"}, false}},
		after:  "model = \"gpt-6-mini\"\n\n[features]\ninstant_interrupt = false\n",
	}, {
		name:   "next to dotted siblings, in their style",
		before: "  features.instant_interrupt = true\nmodel = \"m\"\n",
		edits:  []Edit{{[]string{"features", "unbounded_connection_retries"}, true}},
		after:  "  features.instant_interrupt = true\n  features.unbounded_connection_retries = true\nmodel = \"m\"\n",
	}, {
		name:   "a project's table that has other keys",
		before: "[projects.\"/src/app\"]\nnote = \"mine\"\n",
		edits:  []Edit{{[]string{"projects", "/src/app", "trust_level"}, "trusted"}},
		after:  "[projects.\"/src/app\"]\nnote = \"mine\"\ntrust_level = \"trusted\"\n",
	}, {
		name:   "an inline table: that one line is written again",
		before: "projects = { \"/src/other\" = { trust_level = \"trusted\" } } # inline\nmodel = \"m\"\n",
		edits:  []Edit{{[]string{"projects", "/src/app", "trust_level"}, "trusted"}},
		after:  "projects = {\"/src/app\" = {trust_level = \"trusted\"}, \"/src/other\" = {trust_level = \"trusted\"}} # inline\nmodel = \"m\"\n",
	}, {
		name:   "unset: the line goes, its comment too",
		before: "model = \"m\"\n[features]\ninstant_interrupt = false # off for now\nother = 1\n",
		edits:  []Edit{{[]string{"features", "instant_interrupt"}, nil}},
		after:  "model = \"m\"\n[features]\nother = 1\n",
	}, {
		name:   "unset what is not there: no change",
		before: "model = \"m\"\n",
		edits:  []Edit{{[]string{"features", "instant_interrupt"}, nil}},
		after:  "model = \"m\"\n",
	}, {
		name:   "multi-line arrays and strings on the way stay as they are",
		before: "project_root_markers = [\n  \".git\", # git\n  \".hg\",\n]\nnote = \"\"\"\n[not a table]\nmodel = \"no\"\n\"\"\"\nmodel = \"m\"\n",
		edits:  []Edit{{[]string{"model"}, "n"}, {[]string{"model_reasoning_effort"}, "low"}},
		after:  "project_root_markers = [\n  \".git\", # git\n  \".hg\",\n]\nnote = \"\"\"\n[not a table]\nmodel = \"no\"\n\"\"\"\nmodel = \"n\"\nmodel_reasoning_effort = \"low\"\n",
	}, {
		name:   "Windows line ends stay",
		before: "model = \"m\"\r\n[tui]\r\ntheme = \"dark\"\r\n",
		edits:  []Edit{{[]string{"model_reasoning_effort"}, "low"}},
		after:  "model = \"m\"\r\nmodel_reasoning_effort = \"low\"\r\n[tui]\r\ntheme = \"dark\"\r\n",
	}, {
		name:   "a new file",
		before: "",
		edits:  []Edit{{[]string{"projects", "/src/app", "trust_level"}, "trusted"}},
		after:  "[projects.\"/src/app\"]\ntrust_level = \"trusted\"\n",
	}} {
		t.Run(c.name, func(t *testing.T) {
			got, changed, err := EditText(c.before, c.edits...)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.after {
				t.Errorf("got\n%s\nwant\n%s", got, c.after)
			}
			if changed != (c.before != c.after) {
				t.Errorf("changed = %t", changed)
			}
		})
	}
}

// TestEditTextErrors: what an edit cannot do in place leaves the text as
// it was, and says why.
func TestEditTextErrors(t *testing.T) {
	for _, c := range []struct {
		before string
		edit   Edit
		want   string
	}{
		{"[features]\nx = 1\n", Edit{[]string{"features"}, true}, "features is a table"},
		{"features.x = 1\n", Edit{[]string{"features"}, true}, "features is a table"},
		{"features = true\n", Edit{[]string{"features", "x"}, true}, "features is not a table"},
		{"[[servers]]\nname = \"a\"\n", Edit{[]string{"servers", "name"}, "b"}, "in an array of tables"},
		{"model = \n", Edit{[]string{"model"}, "m"}, "line 1, column 9"},
		{"model = \"m\"\n", Edit{[]string{"model"}, struct{}{}}, "not a TOML value"},
	} {
		got, changed, err := EditText(c.before, c.edit)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q, %s: err = %v, want %q", c.before, c.edit, err, c.want)
		}
		if got != c.before || changed {
			t.Errorf("%q: the text changed to %q", c.before, got)
		}
	}
}

// TestEditFile: the file is written whole, then renamed into place, with
// its mode; a new one is 0600, its folders made.
func TestEditFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "home", FileName)
	if changed, err := EditFile(file, Edit{[]string{"model"}, "m"}); err != nil || !changed {
		t.Fatalf("changed %t, err %v", changed, err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, err := EditFile(file, Edit{[]string{"model"}, "m"}); err != nil || changed {
		t.Errorf("the same value again: changed %t, err %v", changed, err)
	}
	if _, err := EditFile(file, Edit{[]string{"model"}, "n"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v, want 0644: the file keeps its mode", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(file))
	if len(entries) != 1 {
		t.Errorf("the folder holds %d files, want 1: no temporary file left", len(entries))
	}
	b, _ := os.ReadFile(file)
	if string(b) != "model = \"n\"\n" {
		t.Errorf("the file is %q", b)
	}
	// Not TOML: an error that says where, and the file stays.
	write(t, filepath.Dir(file), FileName, "model = \n")
	if _, err := EditFile(file, Edit{[]string{"model"}, "m"}); err == nil || !strings.Contains(err.Error(), file+":1:9") {
		t.Errorf("err = %v", err)
	}
}

// TestEditFileLinks: config.toml is a link to a link to a file among the
// user's dotfiles: that file is written, and the links stay links. A chain
// that loops is replaced by a file, as in Codex.
func TestEditFileLinks(t *testing.T) {
	home, dotfiles := t.TempDir(), t.TempDir()
	target := write(t, dotfiles, "kcodex.toml", "# in git\nmodel = \"m\"\n")
	link := filepath.Join(home, FileName)
	if err := os.Symlink("config-link.toml", link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := os.Symlink(target, filepath.Join(home, "config-link.toml")); err != nil {
		t.Fatal(err)
	}
	if _, err := EditFile(link, Edit{[]string{"model"}, "n"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("config.toml is no longer a link")
	}
	if b, _ := os.ReadFile(target); string(b) != "# in git\nmodel = \"n\"\n" {
		t.Errorf("the linked file is %q", b)
	}

	loop := filepath.Join(t.TempDir(), FileName)
	other := filepath.Join(filepath.Dir(loop), "b.toml")
	if err := os.Symlink("b.toml", loop); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(FileName, other); err != nil {
		t.Fatal(err)
	}
	if _, err := EditFile(loop, Edit{[]string{"model"}, "m"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(loop); fi.Mode()&os.ModeSymlink != 0 {
		t.Error("a link that loops is still a link")
	}
	if b, _ := os.ReadFile(loop); string(b) != "model = \"m\"\n" {
		t.Errorf("the file is %q", b)
	}
}

// TestParseKey: a key as TOML writes it, a part with a dot in it too.
func TestParseKey(t *testing.T) {
	for key, want := range map[string]string{
		"model":                                 "[model]",
		` features . instant_interrupt `:        "[features instant_interrupt]",
		`projects."/src/v1.2".trust_level`:      "[projects /src/v1.2 trust_level]",
		`projects.'C:\src\app'.trust_level`:     `[projects C:\src\app trust_level]`,
		`projects."\u4e2d".trust_level`:         "[projects 中 trust_level]",
		"tui.notifications.sound":               "[tui notifications sound]",
		`"a.b"`:                                 "[a.b]",
		"model_reasoning_effort":                "[model_reasoning_effort]",
		"features.unbounded_connection_retries": "[features unbounded_connection_retries]",
	} {
		path, err := ParseKey(key)
		if err != nil || fmt.Sprint(path) != want {
			t.Errorf("%q: %q, %v; want %s", key, path, err, want)
		}
	}
	for _, key := range []string{"", "a..b", "a.", `"a`, "'a", "a b", "a = 1", "a\nb", "[a]", "a # b"} {
		if path, err := ParseKey(key); err == nil {
			t.Errorf("%q: %q, no error", key, path)
		}
	}
}
