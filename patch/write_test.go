package patch

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// files makes a directory with files in it.
func files(t *testing.T, contents map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range contents {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// check runs a patch in dir and compares what it answers and the files
// after it.
func check(t *testing.T, dir, text, answer string, after map[string]string) {
	t.Helper()
	out, err := run(t, dir, text)
	if err != nil {
		out = err.Error()
	}
	if out != answer {
		t.Errorf("answer:\n got %q\nwant %q", out, answer)
	}
	if got := tree(t, dir); !maps.Equal(got, after) {
		t.Errorf("files after:\n got %q\nwant %q", got, after)
	}
}

func TestRun(t *testing.T) {
	dir := files(t, map[string]string{"main.go": "a\nb\n", "old.txt": "x\n", "was.txt": "one\ntwo\n", "here.txt": "before\n"})
	check(t, dir, text(
		"*** Delete File: old.txt",
		"*** Update File: main.go", "@@", "-b", "+B",
		"*** Update File: was.txt", "*** Move to: sub/dir/is.txt", "@@", "-one", "+ONE",
		"*** Add File: sub/new.txt", "+hello",
		"*** Add File: here.txt", "+after"),
		"Success. Updated the following files:\nA sub/new.txt\nA here.txt\nM main.go\nM sub/dir/is.txt\nD old.txt\n"+
			"Note: here.txt was there before; its old contents are gone.\n",
		map[string]string{"main.go": "a\nB\n", "sub/": "", "sub/dir/": "", "sub/dir/is.txt": "ONE\ntwo\n", "sub/new.txt": "hello\n", "here.txt": "after\n"})
}

// Every part of a patch is checked before any is done, and all that does
// not fit is told at once.
func TestAllOrNothing(t *testing.T) {
	before := map[string]string{"a": "one\n", "b": "two\n", "c": "three\n", "bin": "\xff\xfe\n", "d/": "", "d/x": ""}
	dir := files(t, map[string]string{"a": "one\n", "b": "two\n", "c": "three\n", "bin": "\xff\xfe\n", "d/x": ""})
	check(t, dir, text(
		"*** Update File: a", "@@", "-one", "+ONE",
		"*** Update File: b", "@@", "-zwei", "+TWO",
		"*** Update File: nope", "@@", "-x",
		"*** Update File: bin", "@@", "-x",
		"*** Update File: d", "@@", "-x",
		"*** Delete File: d",
		"*** Add File: d", "+x",
		"*** Add File: c/x", "+x",
		"*** Update File: c", "*** Move to: d", "@@", "-three", "+THREE",
		"*** Delete File: gone"),
		"apply_patch verification failed: Failed to find expected lines in b:\nzwei\n"+
			"Failed to read file to update nope: file does not exist\n"+
			"Failed to read file to update bin: it is not UTF-8 text\n"+
			"Failed to read file to update d: it is a directory\n"+
			"Failed to delete file d: it is a directory\n"+
			"Failed to add file d: it is a directory\n"+
			"Failed to add file c/x: not a directory\n"+
			"Failed to move c to d: it is a directory\n"+
			"Failed to delete file gone: file does not exist\n"+
			"No files were changed", before)
}

// Two changes to one file, under one name or two, are refused: each is
// worked out from the file on disk, and the second would undo the first.
func TestOneFileTwice(t *testing.T) {
	for _, tt := range []struct {
		name  string
		as    string // the second name; "": the same
		setup func(t *testing.T, dir string)
		want  string
	}{
		{"the same path", "./sub/../a", nil, "a: ./sub/../a (as a and as ./sub/../a)"},
		{"the same name", "a", nil, "a: a"},
		{"a link", "b", func(t *testing.T, dir string) { symlink(t, "a", filepath.Join(dir, "b")) }, "a: b (as a and as b)"},
		{"a hard link", "b", func(t *testing.T, dir string) {
			if err := os.Link(filepath.Join(dir, "a"), filepath.Join(dir, "b")); err != nil {
				t.Skip(err)
			}
		}, "a: b (as a and as b)"},
		{"another spelling", "A", needsOneCase, "a: A (as a and as A)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := files(t, map[string]string{"a": "one\ntwo\n"})
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			_, err := run(t, dir, text("*** Update File: a", "@@", "-one", "+ONE", "*** Update File: "+tt.as, "@@", "-two", "+TWO"))
			want := "apply_patch verification failed: multiple operations target one file" + strings.TrimPrefix(tt.want, "a") +
				". Put its changes under one header\nNo files were changed"
			if err == nil || err.Error() != want {
				t.Errorf("error:\n got %v\nwant %s", err, want)
			}
			if data, _ := os.ReadFile(filepath.Join(dir, "a")); string(data) != "one\ntwo\n" {
				t.Errorf("a is %q", data)
			}
		})
	}
}

func symlink(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skip(err)
	}
}

// needsOneCase skips the test unless the disk takes a and A for one file.
func needsOneCase(t *testing.T, dir string) {
	t.Helper()
	probe := filepath.Join(dir, "probe")
	if err := os.WriteFile(probe, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(probe)
	if _, err := os.Stat(filepath.Join(dir, "PROBE")); err != nil {
		t.Skip("this disk tells a from A")
	}
}

// A file moved to its own path stays, changed. Codex's is gone
// (openai/codex issue 34210).
func TestMoveToItself(t *testing.T) {
	for _, tt := range []struct {
		name, to string
		setup    func(t *testing.T, dir string)
		want     map[string]string
		err      bool
	}{
		{"the same path", "./readme.md", nil, map[string]string{"readme.md": "hi\n"}, false},
		{"the same name in capitals", "README.md", needsOneCase, map[string]string{"README.md": "hi\n"}, false},
		{"a link to it", "link", func(t *testing.T, dir string) { symlink(t, "readme.md", filepath.Join(dir, "link")) },
			map[string]string{"readme.md": "hello\n", "link": "hello\n"}, true},
		{"its second name", "hard", func(t *testing.T, dir string) {
			if err := os.Link(filepath.Join(dir, "readme.md"), filepath.Join(dir, "hard")); err != nil {
				t.Skip(err)
			}
		}, map[string]string{"readme.md": "hello\n", "hard": "hello\n"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := files(t, map[string]string{"readme.md": "hello\n"})
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			if _, err := run(t, dir, text("*** Update File: readme.md", "*** Move to: "+tt.to, "@@", "-hello", "+hi")); (err != nil) != tt.err {
				t.Errorf("error %v, want one: %t", err, tt.err)
			}
			if got := tree(t, dir); !maps.Equal(got, tt.want) {
				t.Errorf("files after: %q, want %q", got, tt.want)
			}
		})
	}
}

// Only a new name: the contents stay to the byte, the missing newline at
// the end too.
func TestMoveOnly(t *testing.T) {
	dir := files(t, map[string]string{"a": "one\r\ntwo", "b": "old\n"})
	check(t, dir, text("*** Update File: a", "*** Move to: b"),
		"Success. Updated the following files:\nM b\nNote: b was there before; its old contents are gone.\n",
		map[string]string{"b": "one\r\ntwo"})
}

func TestPermissions(t *testing.T) {
	dir := files(t, map[string]string{"run.sh": "echo a\n", "secret": "a\n", "move.sh": "echo a\n", "plain": ""})
	for name, mode := range map[string]fs.FileMode{"run.sh": 0o755, "secret": 0o600, "move.sh": 0o777} {
		if err := os.Chmod(filepath.Join(dir, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := run(t, dir, text(
		"*** Update File: run.sh", "@@", "-echo a", "+echo b",
		"*** Update File: secret", "@@", "-a", "+b",
		"*** Update File: move.sh", "*** Move to: moved.sh", "@@", "-echo a", "+echo b",
		"*** Add File: new", "+a")); err != nil {
		t.Fatal(err)
	}
	mode := func(name string) fs.FileMode {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode()
	}
	// A new file gets what any program's would: the umask decides.
	for name, want := range map[string]fs.FileMode{"run.sh": 0o755, "secret": 0o600, "moved.sh": 0o777, "new": mode("plain")} {
		if got := mode(name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

// A link stays a link: what it points to is changed.
func TestLinks(t *testing.T) {
	dir := files(t, map[string]string{"real/a": "one\n", "real/b": "one\n", "real/c": "one\n"})
	symlink(t, "real/a", filepath.Join(dir, "a"))
	symlink(t, "real/b", filepath.Join(dir, "b"))
	symlink(t, "real", filepath.Join(dir, "d"))
	symlink(t, "nowhere", filepath.Join(dir, "broken"))
	if _, err := run(t, dir, text(
		"*** Update File: a", "@@", "-one", "+two",
		"*** Delete File: b",
		"*** Update File: d/c", "@@", "-one", "+two",
		"*** Add File: d/new", "+x")); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(filepath.Join(dir, "a")); err != nil || to != "real/a" {
		t.Errorf("a: %q, %v, want a link to real/a", to, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "b")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("b: %v, want it gone", err)
	}
	want := map[string]string{"a": "two\n", "b": "one\n", "c": "two\n", "new": "x\n"}
	if got := tree(t, filepath.Join(dir, "real")); !maps.Equal(got, want) {
		t.Errorf("real: %q, want %q", got, want)
	}
	_, err := run(t, dir, text("*** Add File: broken", "+x"))
	if want := "Failed to add file broken: it is a link to a file that is not there"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error %v, want %s", err, want)
	}
}

// Paths says where a patch really writes, which is what someone asked to
// allow it has to see. Nothing is written here.
func TestPaths(t *testing.T) {
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "work")
	for _, d := range []string{dir, filepath.Join(root, "else")} {
		if err := os.Mkdir(d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "else", "f"), []byte("a\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	symlink(t, "../else", filepath.Join(dir, "link"))
	symlink(t, "../else/f", filepath.Join(dir, "f"))
	for name, want := range map[string]string{
		"a/new":                         "work/a/new",
		"../else/x":                     "else/x",
		filepath.Join(root, "abs"):      "abs",
		"link/x":                        "else/x",
		"link/not/yet/x":                "else/not/yet/x",
		"f":                             "else/f",
		"work/../../else/f":             "else/f",
		filepath.Join(dir, "link", "f"): "else/f",
	} {
		p, err := Parse(text("*** Add File: "+name, "+x"))
		if err != nil {
			t.Fatal(err)
		}
		pl, err := p.Plan(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := pl.Paths(); len(got) != 1 || got[0] != filepath.Join(root, want) {
			t.Errorf("%s: %q, want %s", name, got, filepath.Join(root, want))
		}
	}
	// A move writes one file and removes another.
	p, _ := Parse(text("*** Update File: f", "*** Move to: g", "@@", "-a", "+b"))
	pl, err := p.Plan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(pl.Paths(), " "), filepath.Join(dir, "g")+" "+filepath.Join(dir, "f"); got != want {
		t.Errorf("a move: %s, want %s", got, want)
	}
}

// plan is the plan of a patch in dir.
func plan(t *testing.T, dir, text string) *Plan {
	t.Helper()
	inside(t, dir, text)
	p, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	pl, err := p.Plan(dir)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

// Someone else wrote a file between the plan and its writing: theirs is
// kept, and nothing at all is changed.
func TestStale(t *testing.T) {
	const both = "*** Update File: a\n@@\n-one\n+ONE\n*** Add File: new/b\n+b"
	for _, tt := range []struct{ name, file, contents string }{
		{"another size", "a", "one\nthree\n"},
		{"the same size", "a", "two\n"},
		{"a file where there was none", "new/b", "theirs\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := files(t, map[string]string{"a": "one\n"})
			if err := os.Chtimes(filepath.Join(dir, "a"), time.Time{}, time.Now().Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			pl := plan(t, dir, text(both))
			if err := os.MkdirAll(filepath.Join(dir, "new"), 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, tt.file), []byte(tt.contents), 0o666); err != nil {
				t.Fatal(err)
			}
			want := tree(t, dir)
			err := pl.Apply(t.Context())
			if err == nil || !strings.HasSuffix(err.Error(), "\nNo files were changed") {
				t.Errorf("error %v", err)
			}
			if got := tree(t, dir); !maps.Equal(got, want) {
				t.Errorf("files after: %q, want %q", got, want)
			}
		})
	}
}

// Stopped before anything is in place, a patch leaves nothing behind.
func TestStopped(t *testing.T) {
	before := map[string]string{"a": "one\n"}
	dir := files(t, before)
	ctx, cancel := context.WithCancel(t.Context())
	pl := plan(t, dir, text("*** Update File: a", "@@", "-one", "+ONE", "*** Add File: b", "+b"))
	cancel()
	if err := pl.Apply(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want %v", err, context.Canceled)
	}
	if got := tree(t, dir); !maps.Equal(got, before) {
		t.Errorf("files after: %q, want %q", got, before)
	}
}

// failRename makes the n-th rename from now on fail with err.
func failRename(t *testing.T, n int, err error) {
	t.Cleanup(func() { rename = os.Rename })
	rename = func(from, to string) error {
		if n--; n == 0 {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		}
		return os.Rename(from, to)
	}
}

// A failure half way is told as it is: what is changed, and what is not.
func TestPartial(t *testing.T) {
	dir := files(t, map[string]string{"a": "a\n", "b": "b\n", "c": "c\n"})
	failRename(t, 2, errors.New("no luck"))
	check(t, dir, text(
		"*** Update File: a", "@@", "-a", "+A",
		"*** Update File: b", "@@", "-b", "+B",
		"*** Delete File: c",
		"*** Add File: new/d", "+d"),
		"Failed to write file b: no luck\nThe patch is applied in part. Changed:\nM a\nNot changed:\nM b\nD c\nA new/d",
		map[string]string{"a": "A\n", "b": "b\n", "c": "c\n"})
}
