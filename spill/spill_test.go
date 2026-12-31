package spill

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/programming-pupil/kernel-codex/excerpt"
)

const id = "0197a1f2-0000-7000-8000-000000000001"

// home is a folder for the outputs of all sessions that is not there yet.
func home(t *testing.T) string { return filepath.Join(t.TempDir(), "home", SubDir) }

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// names are the files in the folder of session id.
func names(t *testing.T, f *Folder) string {
	t.Helper()
	es, err := os.ReadDir(f.Dir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var s []string
	for _, e := range es {
		s = append(s, e.Name())
	}
	return strings.Join(s, " ")
}

// bits writes s in pieces of all sizes.
func bits(w io.Writer, s string) {
	for len(s) > 0 {
		n := min(1+rand.IntN(40_000), len(s))
		_, _ = w.Write([]byte(s[:n]))
		s = s[n:]
	}
}

func log(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%06d 订单 ok 🙂 took=%dms\n", i, i%97)
	}
	return b.String()
}

// Most outputs are short, and nobody is told of them: no file of them is ever
// made, nor a folder.
func TestShort(t *testing.T) {
	f := Open(home(t), id, nil, Limits{})
	w := f.New()
	_, _ = w.Write([]byte("ok\n"))
	w.Close()
	w.Drop()
	if _, err := os.Stat(f.base); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a folder for nothing: %v", err)
	}
	if k := f.Save("three\nlines\nof it"); k.Lines != 3 || !k.Whole() || read(t, k.Path) != "three\nlines\nof it" {
		t.Errorf("saved when asked for: %+v", k)
	}
}

// All that is written is in the file, byte for byte, bytes that are no text
// too; only the user gets at it.
func TestWhole(t *testing.T) {
	f := Open(home(t), id, nil, Limits{})
	all := log(60_000) + "\xff\x00 no text, no line end"
	w := f.New()
	bits(w, all)
	if got := names(t, f); got != "1.part" {
		t.Errorf("before anybody is told: %q", got)
	}
	w.Close()
	k := w.Keep()
	w.Drop()
	if got := read(t, k.Path); got != all || !k.Whole() || k.Why != nil {
		t.Errorf("%d bytes of %d, %+v", len(got), len(all), k)
	}
	if k.Lines != excerpt.Lines(all) || k.Path != filepath.Join(f.base, id, "1.txt") {
		t.Errorf("%+v", k)
	}
	for path, want := range map[string]fs.FileMode{k.Path: 0o600, f.Dir(): 0o700 | fs.ModeDir, f.base: 0o700 | fs.ModeDir} {
		if info, err := os.Stat(path); err != nil || info.Mode() != want {
			t.Errorf("%s: %v, %v; want %v", path, info.Mode(), err, want)
		}
	}
}

// Told of while it still comes in, the file goes on under the same name.
func TestGrows(t *testing.T) {
	f := Open(home(t), id, nil, Limits{})
	w := f.New()
	all := log(9000)
	bits(w, all[:100_000])
	one := w.Keep()
	if read(t, one.Path) != all[:100_000] {
		t.Error("the first part is not all there")
	}
	bits(w, all[100_000:])
	w.Close()
	two := w.Keep()
	w.Drop()
	if two.Path != one.Path || read(t, one.Path) != all || !two.Whole() || two.Lines != 9000 {
		t.Errorf("%+v, then %+v", one, two)
	}
}

// Nobody was told of it: it goes, and leaves its room to others.
func TestDrop(t *testing.T) {
	f := Open(home(t), id, nil, Limits{})
	w := f.New()
	bits(w, log(9000))
	w.Drop()
	_, _ = w.Write([]byte("too late"))
	if got := names(t, f); got != "" || f.used != 0 {
		t.Errorf("left: %q, %d bytes", got, f.used)
	}
}

func TestLimits(t *testing.T) {
	f := Open(home(t), id, nil, Limits{Output: 300_001, Session: 500_000})
	all := strings.Repeat("订单\n", 100_000) // 700,000 bytes, 7 a line
	k := f.Save(all)
	if got := read(t, k.Path); len(got) != 299_999 || !strings.HasPrefix(all, got) {
		t.Errorf("%d bytes, ending in %q: want what fits, no half of a character", len(got), got[len(got)-4:])
	}
	if k.Whole() || k.Of != 700_000 || k.Why.Error() != "no more than 300,001 bytes of an output is saved" {
		t.Errorf("%+v", k)
	}
	if k = f.Save(all); k.Bytes > 200_000 || k.Bytes < 199_990 || k.Why.Error() != "no more than 500,000 bytes of a session's outputs is saved" {
		t.Errorf("%+v", k)
	}
	f.limits.Session = f.used // not a byte more
	if k = f.Save(all); k.Path != "" || k.Why == nil || names(t, f) != "1.txt 2.txt" {
		t.Errorf("no room at all: %+v, %s", k, names(t, f))
	}
	// What is there from before counts as well.
	if g := Open(f.base, id, nil, f.limits); g.used != f.used || g.last != 2 {
		t.Errorf("opened again: %d bytes, %d files; want %d, 2", g.used, g.last, f.used)
	}
}

// fill has the disk f writes to be full after n bytes.
func fill(f *Folder, n int) {
	var mu sync.Mutex
	f.write = func(h *os.File, p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(p) <= n {
			n -= len(p)
			return h.Write(p)
		}
		m, _ := h.Write(p[:n])
		n = 0
		return m, syscall.ENOSPC
	}
}

// The disk is full: what nobody was told of goes; of a file the model knows, the
// start stays, and is called that.
func TestDiskFull(t *testing.T) {
	all := log(9000)
	f := Open(home(t), id, nil, Limits{})
	fill(f, 100_000)
	w := f.New()
	bits(w, all)
	w.Close()
	if k := w.Keep(); k.Path != "" || !errors.Is(k.Why, syscall.ENOSPC) || names(t, f) != "" || f.used != 0 {
		t.Errorf("%+v, left: %q, %d bytes", k, names(t, f), f.used)
	}
	f = Open(home(t), id, nil, Limits{})
	fill(f, 100_000)
	w = f.New()
	bits(w, all[:90_000])
	one := w.Keep()
	bits(w, all[90_000:])
	w.Close()
	two := w.Keep()
	w.Drop()
	if got := read(t, one.Path); got != all[:100_000] || two.Path != one.Path || two.Whole() || two.Bytes != 100_000 || !errors.Is(two.Why, syscall.ENOSPC) {
		t.Errorf("%d bytes, %+v", len(got), two)
	}
}

// Where nothing can be written, nothing is saved, and it is said why.
func TestNoFolder(t *testing.T) {
	for name, spoil := range map[string]func(f *Folder) error{
		"a file in its place": func(f *Folder) error {
			return errors.Join(os.MkdirAll(filepath.Dir(f.base), 0o700), os.WriteFile(f.base, nil, 0o600))
		},
		"read only": func(f *Folder) error {
			return errors.Join(os.MkdirAll(filepath.Dir(f.base), 0o700), os.Mkdir(f.base, 0o500))
		},
		"no reading": func(f *Folder) error {
			return errors.Join(os.MkdirAll(filepath.Dir(f.base), 0o700), os.Mkdir(f.base, 0))
		},
		"a link in its place": func(f *Folder) error {
			other := filepath.Join(f.base, "other")
			return errors.Join(os.MkdirAll(other, 0o700), os.Symlink("other", f.Dir()))
		},
		"a link that leads out": func(f *Folder) error {
			return errors.Join(os.MkdirAll(f.base, 0o700), os.Symlink(t.TempDir(), f.Dir()))
		},
	} {
		if os.Getuid() == 0 && !strings.Contains(name, "place") {
			continue // root may do anything
		}
		f := Open(home(t), id, nil, Limits{})
		if err := spoil(f); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(f.base, 0o700) })
		if k := f.Save(log(9000)); k.Path != "" || k.Why == nil || k.Of == 0 {
			t.Errorf("%s: %+v", name, k)
		}
		if f.used != 0 {
			t.Errorf("%s: %d bytes in use", name, f.used)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", `a\b`} {
		if Open(home(t), bad, nil, Limits{}) != nil {
			t.Errorf("a folder for session %q", bad)
		}
	}
	var none *Folder
	w := none.New()
	bits(w, "x")
	w.Close()
	w.Drop()
	if k := w.Keep(); k != (Kept{}) || none.Worth(excerpt.InTokens(10_000), ByShell) || none.Has("/x") || none.Named("/x") || none.Remove() != nil {
		t.Error("no folder keeps nothing")
	}
}

// Somebody removes the folder while the session runs: what is saved next makes
// it anew, and a file that went with it is not spoken of again.
func TestRemovedMeanwhile(t *testing.T) {
	f := Open(home(t), id, nil, Limits{})
	w := f.New()
	bits(w, log(9000))
	one := w.Keep()
	if err := f.Remove(); err != nil {
		t.Fatal(err)
	}
	if k := w.Keep(); k.Path != "" || !errors.Is(k.Why, fs.ErrNotExist) {
		t.Errorf("%+v", k)
	}
	if _, err := f.File(one.Path); !errors.Is(err, errGone) {
		t.Errorf("reading it: %v", err)
	}
	if k := f.Save("next\n"); read(t, k.Path) != "next\n" || k.Path == one.Path {
		t.Errorf("%+v", k)
	}
}

// Killed while it writes, a process leaves half an output behind. Nobody was
// told of it, and its name says so: the next one removes it.
func TestDeadProcess(t *testing.T) {
	f := Open(home(t), id, nil, Limits{})
	k := f.Save("whole\n")
	bits(f.New(), log(9000)) // and it is dead
	if got := names(t, f); got != "1.txt 2.part" {
		t.Fatal(got)
	}
	g := Open(f.base, id, nil, Limits{})
	if got := names(t, g); got != "1.txt" || g.used != int64(len("whole\n")) {
		t.Errorf("%q, %d bytes", got, g.used)
	}
	if n := g.Save("more\n"); n.Path != filepath.Join(f.Dir(), "3.txt") || read(t, k.Path) != "whole\n" {
		t.Errorf("a number twice: %+v", n)
	}
}

func TestFile(t *testing.T) {
	base, elsewhere := home(t), home(t)
	const other, parent = "another", "parent"
	f := Open(base, id, []string{filepath.Join(base, parent), filepath.Join(elsewhere, parent)}, Limits{})
	mine, theirs, before := f.Save("mine\n"), Open(base, other, nil, Limits{}).Save("theirs\n"), Open(base, parent, nil, Limits{}).Save("before\n")
	there, theirsThere := Open(elsewhere, parent, nil, Limits{}).Save("there\n"), Open(elsewhere, other, nil, Limits{}).Save("theirs\n")
	secret := filepath.Join(t.TempDir(), "secret")
	if err := errors.Join(os.WriteFile(secret, []byte("secret"), 0o600), os.Symlink(secret, filepath.Join(f.Dir(), "7.txt")),
		os.Symlink(filepath.Join("..", other, "1.txt"), filepath.Join(f.Dir(), "8.txt")),
		os.WriteFile(filepath.Join(f.Dir(), "notes"), nil, 0o600), os.Mkdir(filepath.Join(f.Dir(), "9.txt"), 0o700)); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		mine.Path:   "mine\n",
		before.Path: "before\n",
		there.Path:  "there\n",
		filepath.Join(f.Dir(), "..", id, "1.txt"): "mine\n",
		theirs.Path:      errOther.Error(),
		theirsThere.Path: errOther.Error(),
		filepath.Join(f.Dir(), "..", other, "1.txt"):   errOther.Error(),
		filepath.Join(f.Dir(), "..", "..", "x"):        errOther.Error(),
		f.Dir():                                        errOther.Error(),
		base:                                           errOther.Error(),
		filepath.Join(f.Dir(), "2.txt"):                errGone.Error(),
		filepath.Join(base, "parent", "5.txt"):         errGone.Error(),
		filepath.Join(f.Dir(), "7.txt"):                "is no saved output",
		filepath.Join(f.Dir(), "8.txt"):                "is no saved output",
		filepath.Join(f.Dir(), "9.txt"):                "is no saved output",
		filepath.Join(f.Dir(), "notes"):                "is no saved output",
		filepath.Join(f.Dir(), "01.txt"):               "is no saved output",
		filepath.Join(f.Dir(), "sub", "1.txt"):         errOther.Error(),
		filepath.Join(f.Dir(), "1.txt", "..", "2.txt"): errGone.Error(),
	} {
		h, err := f.File(path)
		got := ""
		if err == nil {
			b, _ := io.ReadAll(h)
			got = string(b)
			_ = h.Close()
		} else {
			got = err.Error()
		}
		if got != want && (err == nil || !strings.HasSuffix(got, want)) {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	for path, want := range map[string]bool{mine.Path: true, theirs.Path: true, theirsThere.Path: true, base: true, filepath.Join(base, "..", "x"): false, base + "x": false, "1.txt": false} {
		if f.Has(path) != want {
			t.Errorf("Has(%s) = %v", path, !want)
		}
	}
	if !f.Named("rg x "+mine.Path) || !f.Named("rg x "+there.Path) || f.Named("rg x "+secret) {
		t.Error("Named")
	}
	// Removing a session's outputs leaves the others', and what a link leads to.
	if err := errors.Join(os.Symlink(other, filepath.Join(base, "link")), Remove(base, "link"), Remove(base, id), Remove(base, id), Remove(base, ".."), Remove(filepath.Join(base, "none"), id)); err != nil {
		t.Fatal(err)
	}
	if read(t, theirs.Path) != "theirs\n" || read(t, secret) != "secret" || names(t, f) != "" {
		t.Error("Remove removed something else, or not all")
	}
}

// TestOnlyFrom: with no folder of its own nothing is saved, and what the history
// speaks of can be read all the same.
func TestOnlyFrom(t *testing.T) {
	base := home(t)
	k := Open(base, id, nil, Limits{}).Save("before\n")
	f := Open("", id, []string{filepath.Dir(k.Path)}, Limits{})
	if h, err := f.File(k.Path); err != nil {
		t.Error(err)
	} else {
		_ = h.Close()
	}
	if _, err := f.File(filepath.Join(base, "another", "1.txt")); !errors.Is(err, errOther) {
		t.Error(err)
	}
	if !f.Has(k.Path) || f.Has("spill/1.txt") || f.Has(id+"/1.txt") || !f.Named("cat "+k.Path) || f.Named("ls ./"+id) {
		t.Error("it does not know its own paths")
	}
	if f.New() != nil || f.Save("more").Path != "" || f.Worth(excerpt.InTokens(10_000), ByShell) || f.Dir() != "" {
		t.Error("it saves")
	}
	if err := f.Remove(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(k.Path); err != nil {
		t.Error(err)
	}
}

func TestNote(t *testing.T) {
	const path = "/home/lin/.kcodex/tool_outputs/" + id + "/3.txt"
	whole := Kept{Path: path, Bytes: 59_192, Of: 59_192, Lines: 1440}
	start := Kept{Path: path, Bytes: 64 << 20, Of: 90 << 20, Lines: 2_310_400, Why: fullError{"no more than %s of an output is saved", 64 << 20}}
	one := Kept{Path: path, Bytes: 3_145_728, Of: 3_145_728, Lines: 1}
	for _, c := range []struct {
		k    Kept
		p    Part
		how  Reader
		want string
	}{
		{Kept{}, Part{}, ByShell, ""},
		{whole, Part{}, ByShell, "All of it (1,440 lines, 59,192 bytes) is in PATH: search it with rg, or read a part of it with sed -n."},
		{one, Part{From: 1, To: 1}, ByReadFile, "All of it (1 line, 3,145,728 bytes) is in PATH: read_file searches it (find), or reads a part of it (offset, limit)."},
		{whole, Part{More: true}, ByShell, "All of it so far (1,440 lines, 59,192 bytes) is in PATH, and what comes goes there: search it with rg, or read a part of it with sed -n."},
		{whole, Part{From: 1201, To: 1440}, ByShell, "This is from line 1,201 to line 1,440; all of it (1,440 lines, 59,192 bytes) is in PATH: search it with rg, or read a part of it with sed -n."},
		{whole, Part{From: 1201, To: 1440, More: true}, ByShell, "This is from line 1,201 to line 1,440; all of it so far (1,440 lines, 59,192 bytes) is in PATH: search it with rg, or read a part of it with sed -n."},
		{start, Part{}, ByShell, "Only the start of it (2,310,400 lines, 67,108,864 bytes) is in PATH, for no more than 64 MiB of an output is saved: search it with rg, or read a part of it with sed -n."},
	} {
		if got := strings.ReplaceAll(c.k.Note(c.p, c.how), path, "PATH"); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
	f := Open("/home/lin/.kcodex/tool_outputs", id, nil, Limits{})
	if !f.Worth(excerpt.Limit{}, ByShell) || !f.Worth(excerpt.InTokens(1000), ByReadFile) || f.Worth(excerpt.InTokens(100), ByShell) || f.Worth(excerpt.InTokens(10_000), "") {
		t.Error("Worth: a note is some hundred tokens, and is to take no more than a quarter")
	}
}

// Many outputs at once, each its own file; several in several sessions' folders.
func TestAtOnce(t *testing.T) {
	base := home(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for s := range 3 {
		f := Open(base, fmt.Sprint("session-", s), nil, Limits{})
		for i := range 8 {
			all := strings.Repeat(fmt.Sprintf("session %d output %d\n", s, i), 5000)
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				w := f.New()
				done := make(chan struct{})
				go func() { defer close(done); bits(w, all); w.Close() }()
				if i%2 == 0 { // told of while it comes in
					w.Keep()
				}
				<-done
				k := w.Keep()
				w.Drop()
				if b, err := os.ReadFile(k.Path); err != nil || !bytes.Equal(b, []byte(all)) || !k.Whole() {
					t.Errorf("session %d output %d: %d bytes, %v, %+v", s, i, len(b), err, k)
				}
			}()
		}
	}
	close(start)
	wg.Wait()
}

// TestSaveWhole: all of it, or no file at all: also as the room of the session runs out. What
// Like says before is what there is to say after, but for the number. Lesson 101.
func TestSaveWhole(t *testing.T) {
	f := Open(home(t), id, nil, Limits{Output: 3_000, Session: 5_000})
	text := log(60) // about 2,300 bytes
	like, room := f.Like(text)
	if !room {
		t.Error("there is no room for it, it says")
	}
	if k, ok := f.SaveWhole(""); ok || k.Path != "" {
		t.Errorf("there is nothing to save, and it saved %+v", k)
	}
	k, ok := f.SaveWhole(text)
	if !ok || !k.Whole() || read(t, k.Path) != text {
		t.Fatalf("%+v, %v", k, ok)
	}
	if like.Path = k.Path; like.Note(Part{}, ByShell) != k.Note(Part{}, ByShell) {
		t.Errorf("it was to be\n%s\nand is\n%s", like.Note(Part{}, ByShell), k.Note(Part{}, ByShell))
	}
	if k, ok := f.SaveWhole(log(100)); ok || k.Path != "" { // more than one output may be
		t.Errorf("saved %+v", k)
	}
	if _, room := f.Like(log(100)); room {
		t.Error("there is room for more than one output may be, it says")
	}
	if _, ok := f.SaveWhole(text); !ok {
		t.Error("there was room for it once more")
	}
	if k, ok := f.SaveWhole(text); ok || k.Path != "" {
		t.Errorf("there was no room, and it saved %+v", k)
	}
	if _, room := f.Like(text); room {
		t.Error("there is room, it says")
	}
	if got := names(t, f); got != "1.txt 2.txt" {
		t.Errorf("the files are %q", got)
	}
	if _, ok := Open("", id, nil, Limits{}).SaveWhole(text); ok {
		t.Error("it saves without a folder")
	}
}
