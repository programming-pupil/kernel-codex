package diff

import (
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/internal/gittest"
)

// put makes dir/name be v: nil removes it.
func put(t *testing.T, dir, name string, v *Version) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if v == nil {
		return
	}
	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err == nil && v.Mode&fs.ModeSymlink != 0 {
		err = os.Symlink(v.Text, path)
	} else if err == nil {
		err = os.WriteFile(path, []byte(v.Text), v.Mode)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) *Version {
	t.Helper()
	v, err := Read(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestGitWritesTheSame has git write the diff of each change too: it is
// kcodex's, to the byte. (git puts the line a hunk is in, a function say,
// after its second "@@"; that is left out here.)
func TestGitWritesTheSame(t *testing.T) {
	text := func(s string) *Version { return TextOf(s, 0o644) }
	link := TextOf("a.txt", fs.ModeSymlink|0o777)
	long := strings.Repeat("the same line\n", 20)
	tests := []struct {
		name string
		f    File
	}{
		{"changed", File{"a.txt", "a.txt", text("one\ntwo\n"), text("one\n2\n")}},
		{"added", File{"sub/a.txt", "sub/a.txt", nil, text("one\n")}},
		{"added, empty", File{"a.txt", "a.txt", nil, text("")}},
		{"added, to run", File{"run.sh", "run.sh", nil, TextOf("echo\n", 0o755)}},
		{"deleted", File{"a.txt", "a.txt", text("one"), nil}},
		{"deleted, to run", File{"run.sh", "run.sh", TextOf("echo\n", 0o755), nil}},
		{"deleted, a link", File{"l", "l", link, nil}},
		{"a link became a file", File{"l", "l", link, text("one\n")}},
		{"renamed", File{"a.txt", "b/a.txt", text(long), text(long)}},
		{"mode", File{"run.sh", "run.sh", text(long), TextOf(long, 0o755)}},
		{"mode and text", File{"run.sh", "run.sh", text("one\n"), TextOf("two\n", 0o755)}},
		{"a space", File{"my file.txt", "my file.txt", text("one\n"), text("two\n")}},
		{"a quote and a tab", File{"a\"b\tc", "a\"b\tc", text("one\n"), text("two\n")}},
		{"中文", File{"中文 名.txt", "中文 名.txt", text("一\n"), text("二\n")}},
		{"not text", File{"a.bin", "a.bin", text("one\n"), text("o\x00ne\n")}},
	}
	place := regexp.MustCompile(`(?m)^(@@ .*? @@).*$`)
	for _, tt := range tests {
		dir := t.TempDir()
		put(t, dir, tt.f.From, tt.f.Old)
		gittest.Commit(t, dir)
		if tt.f.From != tt.f.To || tt.f.New == nil {
			put(t, dir, tt.f.From, nil)
		}
		put(t, dir, tt.f.To, tt.f.New)
		if tt.f.Old != nil {
			tt.f.Old = readCommitted(t, dir, tt.f)
		}
		if tt.f.New != nil {
			tt.f.New = read(t, dir, tt.f.To)
		}
		gittest.Run(t, dir, "add", "-A")
		want := place.ReplaceAllString(gittest.Run(t, dir, "-c", "core.quotePath=false", "diff", "--cached", "--full-index", "-M", "HEAD"), "$1")
		if got, _, _ := tt.f.Git(); got != want {
			t.Errorf("%s:\n%s\ngit:\n%s", tt.name, got, want)
		}
	}
}

// readCommitted is f's old file as Read has it: written out again next to
// the repository.
func readCommitted(t *testing.T, dir string, f File) *Version {
	t.Helper()
	other := t.TempDir()
	put(t, other, "old", f.Old)
	return read(t, other, "old")
}

// TestGitApplies makes trees of files at random, changes them at random,
// and gives git the diff: git apply makes the new tree of the old one, and
// git apply -R the old one of the new.
func TestGitApplies(t *testing.T) {
	r := rand.New(rand.NewPCG(57, 2))
	text := func() string {
		var b strings.Builder
		for range r.IntN(40) {
			fmt.Fprintf(&b, "%c\n", 'a'+rune(r.IntN(6)))
		}
		return strings.TrimSuffix(b.String(), strings.Repeat("\n", r.IntN(2)))
	}
	modes := []fs.FileMode{0o644, 0o755}
	for round := range 25 {
		dir := t.TempDir()
		var diff strings.Builder
		old, now := map[string]*Version{}, map[string]*Version{}
		for i := range 8 {
			name := fmt.Sprintf([]string{"f%d.txt", "sub/f %d", "中文%d", "q\"%d"}[r.IntN(4)], i)
			f := File{From: name, To: name}
			if r.IntN(4) > 0 {
				f.Old = TextOf(text(), modes[r.IntN(2)])
			}
			if f.Old == nil || r.IntN(4) > 0 {
				f.New = TextOf(text(), modes[r.IntN(2)])
			}
			if f.Old != nil && f.New != nil && r.IntN(3) == 0 {
				f.To = "moved/" + name
			}
			old[f.From], now[f.To] = f.Old, f.New
			put(t, dir, f.From, f.Old)
			if !Same(f.Old, f.New) || f.From != f.To {
				s, _, _ := f.Git()
				diff.WriteString(s)
			}
		}
		at := filepath.Join(t.TempDir(), "turn.diff")
		if err := os.WriteFile(at, []byte(diff.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		check := func(how string, want map[string]*Version) {
			for _, tree := range []map[string]*Version{old, now} {
				for name := range tree {
					if got := read(t, dir, name); !Same(got, want[name]) {
						t.Fatalf("round %d, git apply%s: %s is %+v, want %+v\n%s", round, how, name, got, want[name], diff.String())
					}
				}
			}
		}
		gittest.Run(t, dir, "apply", at)
		check("", now)
		gittest.Run(t, dir, "apply", "-R", at)
		check(" -R", old)
	}
}

func TestRead(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a", TextOf("hi\n", 0o600))
	put(t, dir, "gbk", TextOf("\xd6\xd0\n", 0o600))
	if v := read(t, dir, "none"); v != nil {
		t.Errorf("no file: %+v", v)
	}
	if v := read(t, dir, "a"); v.Text != "hi\n" || v.Binary || v.ID != "45b983be36b73c0788dc9cbcb76cbb80fc7bb057" {
		t.Errorf("a file: %+v", v)
	}
	if v := read(t, dir, "gbk"); v.Text != "" || !v.Binary || v.ID == "" {
		t.Errorf("not UTF-8: %+v", v)
	}
	if v, err := Read(dir); err == nil || !v.Binary || v.ID != "" || Same(v, v) {
		t.Errorf("a directory: %+v, %v", v, err)
	}
	// Too large to show, it still has an id: one byte more, another.
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", MaxText+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	one := read(t, dir, "big")
	if one.Text != "" || !one.Binary || one.ID == "" {
		t.Errorf("a large file: %d bytes of text, binary %v, id %q", len(one.Text), one.Binary, one.ID)
	}
}
