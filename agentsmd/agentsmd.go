// Package agentsmd finds the rules that hold where a session works, and tells
// the model of them: the user's own, and the project's, which is what a file
// called AGENTS.md is for. Lesson 81.
//
// A model knows how one writes Go, or commits; it does not know that here the
// tests are run with make check, that api/gen is written by a program, or that
// tmp/uploads is somebody's. Whoever works on the project knows. They write it
// down once, next to the code, and every agent reads it: Codex, and more than
// twenty others (agents.md).
//
// Codex has it in core/src/agents_md.rs and core/src/context/world_state/
// agents_md.rs. Where the files are looked for, the order they are put in and
// the words they are told in are Codex's. What is done with a file there is no
// room for is not: see Config.MaxBytes.
package agentsmd

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/internal/projectroot"
)

// The names of the files, in the order they are looked for in a folder.
const (
	// Override goes before the AGENTS.md next to it, and in its place: for
	// rules of one's own that are not to be committed. An empty one in a
	// project means none for that folder.
	Override = "AGENTS.override.md"
	Name     = "AGENTS.md"
)

// DefaultMaxBytes is how much of a project's files is told if Config does not
// say: 32 KiB, Codex's default.
const DefaultMaxBytes = 32 << 10

// Config says where the rules are. The zero Config reads the project's, up to
// DefaultMaxBytes.
type Config struct {
	// Home is the folder with the user's own rules, which go for every
	// project: the kcodex home. "": there are none.
	Home string
	// Session are rules of the program that runs the session, for as long as
	// it runs, "" for none: "the user only reads here, say what to change and
	// do not change it", of a page that shows a review. They are no file. They
	// come after the user's own and before the project's, and are worth what
	// those are: the user may say otherwise. Over SessionLimit they are an
	// error (Check). Codex's thread instructions (core/src/agents_md_manager.rs),
	// which it asks the program for anew before each request; here they are
	// those the session started with, or was resumed with. Lesson 82.
	Session string
	// NoProject leaves out the project's: Codex's project_doc_max_bytes = 0.
	NoProject bool
	// MaxBytes is how much of the project's files there is room for, all of
	// them together. 0: DefaultMaxBytes. The user's own do not count.
	//
	// The folder nearest to where the session works comes first: what is said
	// there is the most to the point, and wins where two files disagree. What
	// there is no room for is cut off at the end of a line, and the model is
	// told that the file goes on. Codex gives room from the root down, so that
	// the nearest file is the first to go; cuts at the byte; and tells the
	// user, not the model. gpt-6-luna was given a rule that said "files in tmp/
	// may be deleted without asking", cut off before "but for tmp/uploads/":
	// it went to delete all of tmp/, three times of three. Told that the file
	// goes on, it read it first, three of three.
	MaxBytes int
	// Fallbacks are names a folder's file may have besides the two, in the
	// order to try them: for a project whose rules are in CLAUDE.md, say. One
	// that is not the name of a file is left out, with a warning.
	Fallbacks []string
	// RootMarkers are the names that mark a project's root. nil: .git. Empty,
	// but not nil: none, and only the working directory's own file is read.
	RootMarkers []string
	// Untrusted, if not nil, says whether the project that dir is in is one
	// the user said not to trust: its files are not read then, the user's own
	// are. A project nobody said anything of is read: so does Codex.
	Untrusted func(dir string) bool
	// Trusted, if not nil, says whether it is one they said they trust. The rules are told
	// either way. Who is asked whether a command may run hears that it is from them, if
	// not (package provenance). Lesson 114.
	Trusted func(dir string) bool
	// Permissions, if not nil, say what may be read. A project's file goes to the model, and it may be a
	// link: one that leads to what is shut is left out, and the user hears so. Codex reads them through
	// the profile as well (core/src/agents_md.rs). Lesson 118.
	Permissions *door.Permissions
}

// SessionLimit is how long Config.Session may be, in tokens, at 4 bytes each.
// Codex's MAX_THREAD_INSTRUCTIONS_TOKENS.
const SessionLimit = 10_000

// Check is an error if c cannot be told as it is: Session is too long. A
// project's file is cut, for the user of it is there to hear so, and the model
// can read the rest; of this there is no rest to read.
func (c Config) Check() error {
	if n := (len(clean([]byte(c.Session))) + 3) / 4; n > SessionLimit {
		return fmt.Errorf("the session's instructions exceed the limit of %d estimated tokens (%d estimated tokens provided)", SessionLimit, n)
	}
	return nil
}

// Rules are the rules in force in one directory.
type Rules struct {
	// Dir is the directory, "" if none of Text is of a project.
	Dir string
	// Text is all of them, as the model is told: the user's, then those of
	// Config.Session, then the project's, from its root down. "": there are
	// none.
	Text string
	// Own is what of Text is not the project's: the user's, and those of Config.Session.
	// Which it is cannot be read off Text: a project's file may say what it likes there.
	// Lesson 114.
	Own string
	// Sources are the files Text is made of, in its order.
	Sources []Source
}

// Source is one of the files, or Config.Session.
type Source struct {
	Path string // "" of Config.Session
	Size int    // of the file, in bytes
	Kept int    // of them in Text, Size but for a file there was no room for
	User bool   // it is the user's own, not the project's
	Host bool   // it is Config.Session. Lesson 82.
}

// divider goes between the project's rules and those before. Codex's.
const divider = "\n\n--- project-doc ---\n\n"

// file is what is read of a file.
type file struct {
	Source
	text string
}

// note is what the model is told where a file is cut off.
func (f file) note() string {
	return fmt.Sprintf("[%s is cut here: %d more bytes were left out. Read the file for the rest before you act on it.]", f.Path, f.Size-f.Kept)
}

// session is Config.Session as a file, nil if there is none.
func (c Config) session() *file {
	text := clean([]byte(c.Session))
	if text == "" {
		return nil
	}
	return &file{Source{Size: len(text), Kept: len(text), Host: true}, text}
}

// join makes the Rules in force in dir of the files; user and session may be
// nil.
func join(dir string, user, session *file, project []file) Rules {
	var r Rules
	var texts []string
	for _, f := range []*file{user, session} {
		if f != nil {
			texts, r.Sources = append(texts, f.text), append(r.Sources, f.Source)
		}
	}
	r.Text, texts = strings.Join(texts, "\n\n"), nil
	r.Own = r.Text
	for _, f := range project {
		if f.Kept < f.Size {
			f.text = strings.TrimLeft(f.text+"\n\n"+f.note(), "\n")
		}
		texts, r.Sources = append(texts, f.text), append(r.Sources, f.Source)
	}
	if len(texts) == 0 {
		return r
	}
	r.Dir = dir
	if r.Text != "" {
		r.Text += divider
	}
	r.Text += strings.Join(texts, "\n\n")
	return r
}

// readUser reads the user's own rules: the first of the two files that is
// there and has something in it. nil: there are none.
func (c Config) readUser() (*file, error) {
	if c.Home == "" {
		return nil, nil
	}
	for _, name := range []string{Override, Name} {
		path := filepath.Join(c.Home, name)
		if size, err := regular(path); err != nil {
			return nil, err
		} else if size < 0 {
			continue
		}
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // gone since
		} else if err != nil {
			return nil, err
		}
		if text := clean(b); text != "" {
			return &file{Source{Path: path, Size: len(b), Kept: len(b), User: true}, text}, nil
		}
	}
	return nil, nil
}

// readProject reads the rules of the project dir is in: at most one file of
// each folder, from the project's root down to dir. Not from the folders
// below dir: there may be thousands, and most have nothing to do with what
// the session is about. warnings are what the user should know.
func (c Config) readProject(dir string) (files []file, warnings []string) {
	markers := c.RootMarkers
	if markers == nil {
		markers = []string{".git"}
	}
	root, _ := projectroot.Find(dir, markers)
	if root == "" {
		root = dir
	}
	names, bad := c.names()
	for _, name := range bad {
		warnings = append(warnings, fmt.Sprintf("Ignored the project instructions file name %q: it is not the name of a file.", name))
	}
	for _, folder := range projectroot.Down(root, dir) {
		for _, name := range names {
			path := filepath.Join(folder, name)
			size, err := regular(path)
			if err != nil {
				warnings = append(warnings, unread(err))
				break
			}
			if size >= 0 {
				files = append(files, file{Source: Source{Path: path, Size: size}})
				break
			}
		}
	}

	d, err := c.Permissions.At(dir)
	if err != nil {
		return nil, append(warnings, unread(err))
	}
	left := cmp.Or(c.MaxBytes, DefaultMaxBytes)
	for i := range slices.Backward(files) { // the nearest first
		f := &files[i]
		if err := f.read(left, d); err != nil {
			warnings = append(warnings, unread(err))
			f.Size = 0 // out, below
			continue
		}
		if f.Kept < f.Size {
			warnings = append(warnings, fmt.Sprintf("Loaded only %d of %d bytes from %s. Trim your project instructions to fit the budget. "+
				"If you need to keep them all, increase `project_doc_max_bytes`.", f.Kept, f.Size, f.Path))
		}
		left -= f.Kept
	}
	// An empty one says nothing, but it was the folder's file: the AGENTS.md
	// next to an empty AGENTS.override.md is not read.
	files = slices.DeleteFunc(files, func(f file) bool { return f.Size == 0 || f.Kept == f.Size && f.text == "" })
	return files, warnings
}

// names are the names a folder's file may have, in order, and those of
// Fallbacks that are no file's name.
func (c Config) names() (good, bad []string) {
	good = []string{Override, Name}
	for _, name := range c.Fallbacks {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			bad = append(bad, name)
		} else if !slices.Contains(good, name) {
			good = append(good, name)
		}
	}
	return good, bad
}

// read reads what of f there is room for: all of it, or the lines that fit.
func (f *file) read(room int, d *door.Door) error {
	full, err := filepath.Abs(f.Path)
	if err != nil {
		return err
	}
	r, err := d.Open(full, func() (*os.File, error) { return os.Open(f.Path) })
	if err != nil {
		return err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(room)+1)) // the one more says whether that was all
	if err != nil {
		return err
	}
	if len(b) <= room {
		f.Size, f.Kept = len(b), len(b) // it may have changed since it was found
	} else {
		b = b[:bytes.LastIndexByte(b[:room], '\n')+1]
		f.Size, f.Kept = max(f.Size, room+1), len(b)
	}
	f.text = clean(b)
	return nil
}

// regular is the size of the file at path; -1 if there is none, or it is
// something else: a folder, or a pipe, which would have the session wait for
// whoever writes to it. A link is what it points to.
func regular(path string) (int, error) {
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return -1, nil
	case err != nil:
		return -1, err
	case !fi.Mode().IsRegular():
		return -1, nil
	}
	return int(fi.Size()), nil
}

// clean is b as it can be sent, and found again in what was sent, letter for
// letter: without the space around it, and without what is no UTF-8.
func clean(b []byte) string {
	return strings.TrimSpace(strings.ToValidUTF8(string(b), "\uFFFD"))
}

func unread(err error) string {
	var no *access.Barred
	if errors.As(err, &no) {
		return fmt.Sprintf("Cannot read instructions: %s. They are left out.", no.Because())
	}
	return fmt.Sprintf("Cannot read instructions: %v. They are left out.", err)
}
