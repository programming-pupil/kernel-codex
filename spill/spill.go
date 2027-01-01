// Package spill keeps the whole of an output the model was given a part of, in
// a file, so that it can look up the rest.
//
// Lesson 91 cuts what is too long for the model to read, and says how much is
// gone. To get at it, the model has to run the command again: ten minutes for
// a slow one, another reply for a web page, and for one that sent the wages
// out it must not. So the output is written down before anything is lost of
// it, and the model is told where. Lesson 92.
//
// Codex does so for the output of hooks alone (hooks/src/output_spill.rs), in
// the system's temporary folder. A tool's output it only cuts; openai/codex
// #14206 asks for more.
package spill

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/programming-pupil/kernel-codex/excerpt"
)

// SubDir is the folder in kcodex's home with the outputs of all sessions, a
// folder for each below it. They are there, and not
//
//   - in the working directory: git would see them, and so would the diff of
//     the turn (Lesson 57);
//   - in the system's temporary folder, where Codex has those of hooks: it is
//     swept after some days, and a session resumed then has a path in its
//     history that leads nowhere;
//   - beside the session's file: that one moves as the session is archived,
//     and the history, with the path in it, cannot be changed.
const SubDir = "tool_outputs"

// Limits are how much is kept: of one output, and of a session's together.
type Limits struct{ Output, Session int64 }

// DefaultLimits are those a field of Limits left at 0 stands for. A command
// that never stops writing fills the first in a second or so.
var DefaultLimits = Limits{Output: 64 << 20, Session: 256 << 20}

// Folder is where one session's outputs go. It is safe for use by many
// goroutines. A nil *Folder keeps nothing.
type Folder struct {
	base   string // the folder of all sessions
	id     string
	from   []string // the folders of others whose outputs the history may speak of
	limits Limits

	mu   sync.Mutex
	last int   // the number of the newest file
	used int64 // bytes in the files

	// write writes to a file. Tests have it fail.
	write func(f *os.File, p []byte) (int, error)
}

// Open is the folder of session id below base. from are the folders (Dir) of the
// sessions it was forked from: what they saved it may read too (File), for its
// history speaks of it. They may be below another base. Nothing is made on disk
// before there is something to save.
//
// What a process left half written when it died is removed: no history speaks
// of it. If base is "", or id no name for a folder, nothing is saved; what from
// has can still be read, for the history speaks of it all the same. nil if there
// is nothing of that either.
func Open(base, id string, from []string, l Limits) *Folder {
	if base == "" || !plain(id) {
		if len(from) == 0 {
			return nil
		}
		return &Folder{from: from}
	}
	base, err := filepath.Abs(base)
	if err != nil {
		return nil
	}
	if l.Output <= 0 {
		l.Output = DefaultLimits.Output
	}
	if l.Session <= 0 {
		l.Session = DefaultLimits.Session
	}
	f := &Folder{base: base, id: id, from: from, limits: l, write: (*os.File).Write}
	f.look()
	return f
}

// plain says whether id can be the name of a folder, and of nothing else.
func plain(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\`+"\x00")
}

// Dir is the folder; "" if nothing is saved.
func (f *Folder) Dir() string {
	if !f.saves() {
		return ""
	}
	return filepath.Join(f.base, f.id)
}

func (f *Folder) saves() bool { return f != nil && f.base != "" }

// readable are the folders the session may read from.
func (f *Folder) readable() []string {
	switch {
	case f == nil:
		return nil
	case !f.saves():
		return f.from
	}
	return append([]string{f.Dir()}, f.from...)
}

// Folders are those whose files the model may read: the session's own, and those of the
// sessions it was forked from. None, if nothing was saved. Lesson 111.
func (f *Folder) Folders() []string { return f.readable() }

// The names of a file: part while nobody was told of it, saved from then on.
// So whatever has the second name was announced, and holds what was said it
// holds; a file with the first one is nobody's once its process is gone.
func part(n int) string  { return strconv.Itoa(n) + ".part" }
func saved(n int) string { return strconv.Itoa(n) + ".txt" }

// number is the n of name, if it is one of ours, with ext.
func number(name, ext string) (n int, ok bool) {
	s, ok := strings.CutSuffix(name, ext)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n > 0 && strconv.Itoa(n) == s
}

// look finds out what is there from before.
func (f *Folder) look() {
	dir, err := f.dir()
	if err != nil {
		return // nothing yet, or nothing to be had: the first file will say
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		if n, ok := number(e.Name(), ".part"); ok {
			f.last = max(f.last, n)
			_ = dir.Remove(e.Name())
		}
		if n, ok := number(e.Name(), ".txt"); ok {
			f.last = max(f.last, n)
			if info, err := e.Info(); err == nil {
				f.used += info.Size()
			}
		}
	}
}

// dir opens the folder. It has to be one, not a link to another.
func (f *Folder) dir() (*os.Root, error) { return open(f.base, f.id) }

func open(base, id string) (*os.Root, error) {
	b, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	info, err := b.Lstat(id)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", filepath.Join(base, id))
	}
	return b.OpenRoot(id)
}

// create makes the next file, and the folders it is in if they are not there:
// only the user can get into them, for an output may have in it what a session's
// file may, a key say.
func (f *Folder) create() (h *os.File, n int, err error) {
	if err := os.MkdirAll(f.base, 0o700); err != nil {
		return nil, 0, err
	}
	b, err := os.OpenRoot(f.base)
	if err != nil {
		return nil, 0, err
	}
	err = b.Mkdir(f.id, 0o700)
	_ = b.Close()
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, 0, err
	}
	dir, err := f.dir()
	if err != nil {
		return nil, 0, err
	}
	defer dir.Close()
	for {
		f.mu.Lock()
		f.last++
		n = f.last
		f.mu.Unlock()
		if _, err := dir.Lstat(saved(n)); err == nil {
			continue // somebody else's: a number is never used twice
		}
		h, err = dir.OpenFile(part(n), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if !errors.Is(err, fs.ErrExist) {
			return h, n, err
		}
	}
}

// in does what do does in the folder.
func (f *Folder) in(do func(dir *os.Root) error) error {
	dir, err := f.dir()
	if err != nil {
		return err
	}
	defer dir.Close()
	return do(dir)
}

// The errors of an output that is not saved, or not all of it, for there is
// too much.
type fullError struct {
	what string
	n    int64
}

func (e fullError) Error() string { return fmt.Sprintf(e.what, size(e.n)) }

// size is n bytes for a person: whole MiB if it is that.
func size(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return Thousands(n) + " bytes"
}

// take sets room aside for n more bytes of an output that has had of them: as
// many as there may be, and why no more.
func (f *Folder) take(had, n int64) (room int64, why error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	room = n
	if left := f.limits.Output - had; left < room {
		room, why = max(left, 0), fullError{"no more than %s of an output is saved", f.limits.Output}
	}
	if left := f.limits.Session - f.used; left < room {
		room, why = max(left, 0), fullError{"no more than %s of a session's outputs is saved", f.limits.Session}
	}
	f.used += room
	return room, why
}

func (f *Folder) give(n int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.used -= n
}

// Save keeps text, all there is of an output.
func (f *Folder) Save(text string) Kept {
	w := f.New()
	_, _ = w.Write([]byte(text))
	w.Close()
	return w.Keep()
}

// SaveWhole keeps text if there is room for all of it, and nothing of it if not: whoever
// has all of it still, and is about to let go of it, has no use for the start. Lesson 101.
func (f *Folder) SaveWhole(text string) (Kept, bool) {
	if !f.fits(text) {
		return Kept{}, false
	}
	k := f.Save(text)
	return k, k.Whole()
}

// Like is what SaveWhole would return, but for the number of the file: to know how long that
// is, and that there is room.
func (f *Folder) Like(text string) (Kept, bool) {
	if !f.fits(text) {
		return Kept{}, false
	}
	n := int64(len(text))
	return Kept{Path: f.path(1000), Bytes: n, Lines: excerpt.Lines(text), Of: n}, true
}

// fits says whether text is something, and there is room for all of it.
func (f *Folder) fits(text string) bool {
	if !f.saves() || text == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return int64(len(text)) <= min(f.limits.Output, f.limits.Session-f.used)
}

// Remove removes all outputs of session id below base. That there are none is
// no error.
func Remove(base, id string) error {
	if base == "" || !plain(id) {
		return nil
	}
	b, err := os.OpenRoot(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer b.Close()
	return b.RemoveAll(id) // a link in its place goes, not what it leads to
}

// Remove removes the folder and all in it: the session is not kept.
func (f *Folder) Remove() error {
	if !f.saves() {
		return nil
	}
	return Remove(f.base, f.id)
}

// The errors of File, in words for the model.
var (
	errOther = errors.New("that is an output another session saved: only this session's own can be read")
	errGone  = errors.New("the saved output is not there any more: somebody deleted it. What the conversation has of it is all that is left; say so, or run what made it again if that does no harm")
)

// Has says whether path is below the folder of all sessions' outputs, or would
// be: such a path is for File.
func (f *Folder) Has(path string) bool {
	for _, dir := range f.readable() {
		if rel, err := filepath.Rel(filepath.Dir(dir), path); filepath.IsAbs(path) && err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// Named says whether text, a command line, speaks of a saved output.
func (f *Folder) Named(text string) bool {
	return slices.ContainsFunc(f.readable(), func(dir string) bool {
		return strings.Contains(text, filepath.Dir(dir)+string(filepath.Separator))
	})
}

// File opens the saved output at path to read it: one of the session's own, or
// of those it was forked from. Not another's, nor anything else that is there;
// and no link is followed out of the folder.
func (f *Folder) File(path string) (*os.File, error) {
	path = filepath.Clean(path)
	folder, name := filepath.Dir(path), filepath.Base(path)
	if !slices.Contains(f.readable(), folder) {
		return nil, errOther
	}
	if _, ok := number(name, ".txt"); !ok {
		return nil, fmt.Errorf("%s is no saved output", path)
	}
	dir, err := open(filepath.Dir(folder), filepath.Base(folder))
	if err != nil {
		return nil, gone(err)
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, gone(err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no saved output", path)
	}
	return dir.Open(name)
}

func gone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return errGone
	}
	return err
}
