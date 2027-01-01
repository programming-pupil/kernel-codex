// Package door is the one way for the model's hand to a file (Lesson 118): it has the table of what may
// be read and written (package access), knows what its lines are about on this machine, and looks at
// each file as it is opened.
//
// As it is opened, and not before: between a look at a path and the opening of it, a link may come to
// lead somewhere else. So what has been opened is what is looked at, and a file is written in the
// folder that was looked at, whatever its name leads to by then.
//
// It is for what kcodex opens itself. A command opens what it likes, until there is a cage around it
// (Lesson 120); of one that only looks, it is known beforehand what it will read, and the door is asked
// about that.
//
// There may be more tables than one: the user's own, what a project asks for, what the admin does not
// let anybody read (Lesson 119). Each is asked by itself, and only what all of them let is let. So who
// writes one more can take away and never give, whatever is in it: nobody has to go through what might
// be, a pattern, a line further in, a profile built on another.
package door

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Setting is what the names in a table stand for.
type Setting struct {
	// Roots are the folders the session works in, :workspace_roots, absolute.
	Roots []string
	// Project is the root of the project they are in, if that is further up. Who starts kcodex in a
	// folder of the project means the same config/secrets.yaml as who starts it at the top: what is denied
	// below :workspace_roots is denied below Project too. What is let is not: it is let where the session works.
	Project string
	// Home is ~, and Tmp :tmpdir; "": there is none.
	Home, Tmp string
	// Also are folders of kcodex's own: what it has saved there for the model to read, it may read, if no
	// line says otherwise.
	Also []string
}

// Door is a profile, on this machine. The nil Door lets everything through: whoever gives no profile has
// what there was before there were any.
type Door struct {
	profile access.Profile
	at      Setting
	tables  []Table // each that holds, the profile's first
}

// Table is one of a door's tables.
type Table struct {
	access.Profile
	// Limit: it is not the profile's own, but takes something away from it.
	Limit bool
	// Now's; nil: they are made up each time.
	entries []access.Entry
	twins   func() map[access.ID]access.Line
}

// New is a door that keeps to p, and to each of limits besides. An error says what in them is no line.
func New(p access.Profile, at Setting, limits ...access.Profile) (*Door, error) {
	d := &Door{profile: p, at: at}
	for i, p := range append([]access.Profile{p}, limits...) {
		if err := p.Check(); err != nil {
			return nil, fmt.Errorf("permissions %s: %w", p.Name, err)
		}
		if !p.Holds() {
			continue
		}
		for _, l := range p.Files {
			if strings.HasPrefix(l.At, "~") && at.Home == "" {
				return nil, fmt.Errorf("permissions %s: %s: nobody said where ~ is", p.Name, l.Where())
			}
		}
		if slices.ContainsFunc(p.Roots, func(dir string) bool { return strings.HasPrefix(dir, "~") }) && at.Home == "" {
			return nil, fmt.Errorf("permissions %s: nobody said where ~ is", p.Name)
		}
		d.tables = append(d.tables, Table{Profile: p, Limit: i > 0})
	}
	if d.tables == nil {
		return nil, nil
	}
	return d, nil
}

// Profile is what the door keeps to, but for what limits it.
func (d *Door) Profile() access.Profile {
	if d == nil {
		return access.Profile{Kind: access.Disabled}
	}
	return d.profile
}

// Now is the door as it is now, for who has a hundred questions at once: what its lines are about is looked at
// once, and not each time.
func (d *Door) Now() *Door {
	if d == nil {
		return nil
	}
	now := *d
	now.tables = d.Tables()
	for i := range now.tables {
		entries := now.tables[i].entries
		now.tables[i].twins = sync.OnceValue(func() map[access.ID]access.Line { return d.findTwins(entries) })
	}
	return &now
}

// Denies says whether there is a line that denies something.
func (d *Door) Denies() bool {
	return d != nil && slices.ContainsFunc(d.tables, func(t Table) bool {
		return slices.ContainsFunc(t.Files, func(l access.Line) bool { return l.Mode == access.Deny })
	})
}

// Table is the lines of the profile's own table with their places, as they are now.
func (d *Door) Table() []access.Entry {
	if all := d.Tables(); len(all) > 0 && !all[0].Limit {
		return all[0].entries
	}
	return nil
}

// Tables are all the door's tables, with the places of their lines as they are now: a folder that was not
// there when the session began may be by now, and a link may lead somewhere else. It takes some hundred looks
// at the disk, each a thousandth of a millisecond or two.
func (d *Door) Tables() []Table {
	if d == nil {
		return nil
	}
	all := slices.Clone(d.tables)
	for i, t := range all {
		if t.entries == nil {
			all[i].entries = d.places(t)
		}
	}
	return all
}

// Entries are t's lines, with their places.
func (t Table) Entries() []access.Entry { return t.entries }

// Said is a line, as it is said to who works in the first of the folders a session has: Path is from there, if
// it is in there, and no link in it is followed.
type Said struct {
	Path, Pattern string
	Mode          access.Mode
}

// Lines are t's lines so. They are the same as long as nobody changes the table or the folder, whatever is on
// the disk.
func (d *Door) Lines(t Table) (all []Said) {
	var by []access.Line // each is from
	for _, l := range t.Files {
		sub, glob, err := l.Split()
		if err != nil {
			continue
		}
		pattern := ""
		if glob != nil {
			pattern = strings.TrimPrefix(strings.TrimPrefix(l.Sub, sub), "/")
		}
		for _, base := range d.bases(l, t.Roots) {
			path := filepath.Join(base, filepath.FromSlash(sub))
			if rel, err := filepath.Rel(d.at.Roots[0], path); err == nil && filepath.IsLocal(rel) {
				path = rel
			}
			i := slices.IndexFunc(all, func(o Said) bool { return o.Path == path && o.Pattern == pattern })
			switch {
			case i < 0:
				all, by = append(all, Said{path, pattern, l.Mode}), append(by, l)
			case l.Over(by[i]):
				all[i].Mode, by[i] = l.Mode, l
			}
		}
	}
	return all
}

// Vain is a line that says that something may be had, where another table does not let it.
type Vain struct {
	Line access.Line
	By   access.Verdict
}

// Vain are the lines that give nothing here, for who wrote them to know: a project cannot let itself write in
// a folder, and the user cannot read what the admin lets nobody read. Those that came from nobody's file are
// left out, and so is what .git and the like are kept from.
func (d *Door) Vain() (all []Vain) {
	tables := d.Tables()
	for i, t := range tables {
		for _, e := range t.entries {
			if e.Mode == access.Deny || e.Glob != nil || e.Kept != "" || e.From == "" || strings.HasPrefix(e.From, ":") {
				continue
			}
			for j, o := range tables {
				if v := d.say(o, e.Place, e.Mode); i != j && !v.OK && v.Kept == "" {
					all = append(all, Vain{e.Line, v})
					break
				}
			}
		}
	}
	return all
}

// places are t's lines with their places.
//
// A line about a place nobody can get to, for its links go round or a folder on the way is shut, is about
// nothing now; it is looked at again the next time.
func (d *Door) places(t Table) []access.Entry {
	table := []access.Entry{}
	for _, l := range t.Files {
		sub, glob, err := l.Split()
		if err != nil {
			continue // New has seen to it
		}
		for _, base := range d.bases(l, t.Roots) {
			if p, err := whereis.Of(filepath.Join(base, filepath.FromSlash(sub))); err == nil {
				table = append(table, access.Entry{Line: l, Place: p, Glob: glob})
			}
		}
	}
	if t.Partial { // it says nothing of what is kept: see say
		return table
	}
	return append(table, kept(table)...)
}

// bases are the folders l.At stands for; more are those of the profile, for Workspace.
func (d *Door) bases(l access.Line, more []string) []string {
	switch l.At {
	case access.Root:
		return []string{string(filepath.Separator)}
	case access.Workspace:
		if l.In != "" {
			return []string{l.In}
		}
		all := slices.Clone(d.at.Roots)
		for _, dir := range more {
			all = append(all, d.home(dir))
		}
		if l.Mode == access.Deny && l.Sub != "" && d.at.Project != "" && !slices.Contains(all, d.at.Project) {
			all = append(all, d.at.Project)
		}
		return all
	case access.TmpDir:
		if filepath.IsAbs(d.at.Tmp) {
			return []string{d.at.Tmp}
		}
		return nil
	case access.SlashTmp:
		return []string{"/tmp"}
	case access.Minimal:
		return nil
	}
	return []string{d.home(l.At)}
}

// home is path with what ~ stands for in front.
func (d *Door) home(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		return filepath.Join(d.at.Home, filepath.FromSlash(rest))
	}
	return filepath.FromSlash(path)
}

// kept are the places that the kept folders lead to, right below each folder that may be written, if that is
// not where they are: a link, or .git as a file, as in a linked worktree and in a submodule, which says where
// the repository is; and that may share its settings and hooks with another (commondir). Who has a line
// for the kept folder itself has seen to that.
func kept(table []access.Entry) (more []access.Entry) {
	add := func(l access.Line, name, path string) {
		if p, err := whereis.Of(path); err == nil {
			more = append(more, access.Entry{Line: l, Place: p, Kept: name})
		}
	}
	for _, e := range table {
		if e.Mode != access.Write {
			continue
		}
		for _, name := range access.Kept {
			path := filepath.Join(e.Place.Path, name)
			info, err := os.Lstat(path)
			if err != nil || info.IsDir() {
				continue // by its name it is kept
			}
			p, err := whereis.Name(path)
			if err != nil || slices.ContainsFunc(table, func(o access.Entry) bool { return o.Mode == access.Write && same(o.Place, p) }) {
				continue
			}
			add(e.Line, name, path)
			if name != ".git" {
				continue
			}
			dir := gitDir(path)
			if dir == "" {
				continue
			}
			add(e.Line, name, dir)
			if common := firstLine(filepath.Join(dir, "commondir")); common != "" {
				add(e.Line, name, beside(dir, common))
			}
		}
	}
	return more
}

// gitDir is where the .git that is a file says that the repository is, or the link; "": it says nothing.
func gitDir(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if info.IsDir() {
		return path
	}
	if to, ok := strings.CutPrefix(firstLine(path), "gitdir:"); ok {
		return beside(filepath.Dir(path), strings.TrimSpace(to))
	}
	return ""
}

func beside(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// firstLine is the first line of the small file at path; "" if it is none.
func firstLine(path string) string {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<16 {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

func same(a, b access.Place) bool {
	x, y := a.Steps[len(a.Steps)-1], b.Steps[len(b.Steps)-1]
	return x.ID != "" && x.ID == y.ID
}

// Ask says whether what path, absolute, leads to may be read, or written.
func (d *Door) Ask(path string, what access.Mode) access.Verdict {
	p, err := whereis.Of(path)
	v := d.judge(p, err, path, what)
	if d != nil && v.OK && what == access.Write && d.profile.Holds() {
		if info, err := os.Lstat(p.Path); err == nil && info.Mode().IsRegular() && whereis.Names(info) > 1 {
			v.OK, v.Names = false, whereis.Names(info)
		}
	}
	return v
}

// AskName is Ask about what carries the name: of a link, the link; and of a file with more names, this one.
// It is for who removes a file, or puts another in its place: what it was called besides is there still.
func (d *Door) AskName(path string, what access.Mode) access.Verdict {
	p, err := whereis.Name(path)
	return d.judge(p, err, path, what)
}

// Folder opens the folder that has, or is to have, the file at path, which is absolute, and says whether the name
// may be written there. What is done in it is done there, wherever the path leads by then.
func (d *Door) Folder(path string) (*os.Root, access.Verdict, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, access.Verdict{}, err
	}
	p, err := whereis.Name(path)
	v := d.judge(p, err, path, access.Write)
	if err == nil {
		var info fs.FileInfo
		info, err = root.Stat(".")
		if err == nil && (len(p.Steps) < 2 || p.Steps[len(p.Steps)-2].ID != whereis.ID(info, filepath.Dir(p.Path))) {
			err = fmt.Errorf("%s: another folder took its place as it was opened", filepath.Dir(path))
		}
	}
	if err != nil {
		root.Close()
		return nil, v, err
	}
	return root, v, nil
}

func (d *Door) judge(p access.Place, err error, path string, what access.Mode) access.Verdict {
	switch {
	case d == nil:
		return access.Verdict{What: what, OK: true, Path: path}
	case err != nil:
		return access.Verdict{What: what, Path: path, Lost: reason(err).Error()}
	}
	tables := d.Tables()
	v := d.say(tables[0], p, what)
	from := 0
	for i, t := range tables[1:] {
		if o := d.say(t, p, what); rank(o) > rank(v) {
			v, from = o, i+1
		}
	}
	if len(v.But) > 0 && len(tables) > 1 { // what one table opens in there, another may shut
		v.But = slices.DeleteFunc(slices.Clone(v.But), func(l access.Line) bool {
			return slices.ContainsFunc(tables[from].entries, func(e access.Entry) bool {
				return e.Line == l && slices.ContainsFunc(tables, func(t Table) bool { return !d.say(t, e.Place, access.Read).OK })
			})
		})
	}
	return v
}

// rank is how much is taken away: nothing, what somebody can say yes to, or what nobody can.
func rank(v access.Verdict) int {
	switch {
	case v.OK:
		return 0
	case !v.Final():
		return 1
	}
	return 2
}

// say is what one table says of what is at p.
//
// That .git is kept, in what may be written, is for a table to say that is about everything. One that only
// takes away, and lets write all there is in the folder, has not said anything of .git; and whoever wrote the
// profile may have seen to it with a line.
func (d *Door) say(t Table, p access.Place, what access.Mode) access.Verdict {
	v := access.Judge(t.entries, p, what)
	if t.Partial && v.Kept != "" {
		v.OK, v.Kept = true, ""
	}
	if v.Nothing && t.Partial {
		v = access.Verdict{What: what, OK: true, Path: p.Path, Nothing: true}
	}
	if v.OK {
		if l := d.twin(t, p); l != nil {
			v.OK, v.Line, v.Kept, v.Nothing = false, *l, "", false
		}
	}
	if v.Nothing && !v.OK && what == access.Read {
		for _, dir := range d.at.Also {
			if in, err := whereis.Of(dir); err == nil && p.In(in) {
				return access.Verdict{What: what, OK: true, Path: p.Path, Line: access.Line{At: dir, Mode: access.Read}}
			}
		}
	}
	return v
}

// twin is the line that denies the file p under another name it has; nil: none does. Of a file with a line of
// its own nobody has to look for it: it is the same file, whatever it is called. Of a folder the line says nothing
// about a name outside it, nor does a pattern about a name that does not fit; so, if the file has more names than
// this, they are looked for where the line is about, and if that is more than the project, in the project (lookIn).
//
// It does not look forever: in a package manager's folder each file has several names, and to let none of them be
// read for that would be no help to anybody. Somebody who can give a file a second name can keep it from being
// found, in a big enough heap of others. Nor is one found if a line about the whole disk is all that shuts the
// file, and where that line fits is not in the project: with its own folder in the line, it is.
func (d *Door) twin(t Table, p access.Place) *access.Line {
	info, err := os.Lstat(p.Path)
	if err != nil || whereis.Names(info) < 2 {
		return nil
	}
	if l, ok := d.shutTwins(t)[whereis.ID(info, p.Path)]; ok {
		return &l
	}
	return nil
}

func (d *Door) shutTwins(t Table) map[access.ID]access.Line {
	if t.twins != nil {
		return t.twins()
	}
	return d.findTwins(t.entries)
}

// findTwins are the files with more names than one that table denies, each with its line: those near the top of
// where the line is about first.
func (d *Door) findTwins(table []access.Entry) map[access.ID]access.Line {
	twins := map[access.ID]access.Line{}
	about := map[string][]access.Entry{} // by where to look: most patterns are about all of the project
	var order []access.Place
	for _, e := range table {
		if e.Mode != access.Deny || e.Glob == nil && !e.There() {
			continue
		}
		for _, in := range d.lookIn(e.Place) {
			if about[in.Path] == nil {
				order = append(order, in)
			}
			about[in.Path] = append(about[in.Path], e)
		}
	}
	for _, in := range order {
		lines := about[in.Path]
		left := mostTwins
		for dirs := []access.Place{in}; len(dirs) > 0 && left > 0; dirs = dirs[1:] {
			all, _ := readDir(dirs[0].Path)
			for _, f := range all {
				if left--; left < 0 {
					break
				}
				here := named(dirs[0], f.Name())
				i := slices.IndexFunc(lines, func(e access.Entry) bool { return e.Glob == nil || !f.IsDir() && e.Hits(here) })
				if i < 0 && !f.IsDir() {
					continue // most are not what it is about, and to look at each takes ten times as long
				}
				info, err := f.Info()
				if err != nil {
					continue
				}
				next := below(dirs[0], info)
				if f.IsDir() {
					dirs = append(dirs, next)
				} else if whereis.Names(info) > 1 && access.Judge(table, next, access.Read).Line.Mode == access.Deny {
					twins[whereis.ID(info, next.Path)] = lines[i].Line
				}
			}
		}
	}
	return twins
}

// lookIn is where to look for the files that a line about at is about: there; or, if the folders that the session
// works in are in there, in those alone, and in the project they are in. /**/secrets.yaml is about the whole disk:
// who goes through that is not done before the user gives up, or stops before it comes to the project; and a Mac asks
// the user if kcodex may see their documents, when all that the model wanted was a file of the project.
func (d *Door) lookIn(at access.Place) (in []access.Place) {
	dirs := slices.Clone(d.at.Roots)
	for _, t := range d.tables { // what one table adds, another may have a line about: Lesson 119
		for _, dir := range t.Roots {
			dirs = append(dirs, d.home(dir))
		}
	}
	dirs = append(dirs, d.at.Project)
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		p, err := whereis.Of(dir)
		if err == nil && p.In(at) && !slices.ContainsFunc(in, func(o access.Place) bool { return o.Path == p.Path }) {
			in = append(in, p)
		}
	}
	if in == nil {
		return []access.Place{at}
	}
	return in
}

// readDir is os.ReadDir, and a test sees what is listed.
var readDir = os.ReadDir

// below is the place of what is called as info says in the folder dir.
func below(dir access.Place, info fs.FileInfo) access.Place {
	p := named(dir, info.Name())
	p.Steps[len(p.Steps)-1].ID = whereis.ID(info, p.Path)
	return p
}

// named is below for a file nobody has looked at: for a pattern its name is enough.
func named(dir access.Place, name string) access.Place {
	return access.Place{Path: filepath.Join(dir.Path, name), Steps: append(slices.Clip(dir.Steps), access.Step{Name: name})}
}

// mostTwins is how many files are looked at for that, in each place that is looked in.
const mostTwins = 10_000

// Open opens the file or folder at path, absolute, for the model to read, with open, which knows how. It is
// asked about before, for what is not to be read is not to be opened either, and who asks for it hears so
// whether it is there or not; and looked at after, for that is when it is known which file it is.
func (d *Door) Open(path string, open func() (*os.File, error)) (*os.File, error) {
	if err := d.Ask(path, access.Read).Err(); err != nil {
		return nil, err
	}
	f, err := open()
	if err != nil {
		return nil, err
	}
	if err := d.Opened(f, path); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Opened says whether f, which was opened at path, may be read. Whoever opens a file for the model in another
// way than with Open calls it before the first byte is read. What counts is the file that is open: if path
// leads to another by now, that is an error as well.
func (d *Door) Opened(f *os.File, path string) error {
	if d == nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	p, err := whereis.Of(path)
	if err == nil && p.Steps[len(p.Steps)-1].ID != whereis.ID(info, p.Path) {
		return fmt.Errorf("%s: another file took its place as it was opened. Try again", path)
	}
	return d.judge(p, err, path, access.Read).Err()
}

// Hidden is something in a folder that is not to be read.
type Hidden struct {
	Path string // "": nobody can say which, for there was no end of files to look at
	Line access.Line
}

// The most that Inside looks at: after that it says that it does not know.
const (
	mostFiles = 50_000
	mostTime  = 2 * time.Second
)

// Inside is what whoever reads all there is in the folder dir would come by, and is not to read; nil:
// nothing. It is looked for, not guessed: with **/*.env denied, a search through a project that has none
// is like any other.
func (d *Door) Inside(dir string) *Hidden {
	if d == nil {
		return nil
	}
	p, err := whereis.Of(dir)
	if err != nil {
		return &Hidden{}
	}
	if _, err := os.Lstat(dir); err != nil && errors.Is(err, fs.ErrNotExist) {
		return nil // nothing is in there
	}
	if v := d.Ask(dir, access.Read); v.Line.Mode == access.Deny { // it is in there itself
		return &Hidden{v.Path, v.Line}
	}
	until := time.Now().Add(mostTime) // for all of them
	for _, t := range d.Tables() {
		if h := d.inside(t, p, until); h != nil {
			return h
		}
	}
	return nil
}

func (d *Door) inside(t Table, p access.Place, until time.Time) *Hidden {
	var globs []access.Entry
	for _, e := range t.entries {
		switch {
		case e.Mode != access.Deny || e.Glob == nil && !e.There():
		case e.Glob == nil && (e.Place.In(p) || severalNames(e.Place.Path)):
			return &Hidden{e.Place.Path, e.Line}
		case e.Glob != nil && e.Under(p):
			globs = append(globs, e)
		}
	}
	// A file of what is denied may be in dir by a second name, which no line is about and no pattern fits.
	s := search{globs: globs, twins: d.shutTwins(t), until: until}
	for _, l := range s.twins {
		s.line = l
	}
	if len(globs) > 0 {
		s.line = globs[0].Line
	} else if len(s.twins) == 0 {
		return nil
	}
	return s.in(p)
}

// severalNames says whether the file at path has more than one: another may be anywhere, and no line is about
// it.
func severalNames(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && whereis.Names(info) > 1
}

type search struct {
	globs []access.Entry
	twins map[access.ID]access.Line
	line  access.Line // one of theirs, for when there is no end of files
	until time.Time
	seen  int
}

func (s *search) in(p access.Place) *Hidden {
	for _, g := range s.globs {
		if g.Hits(p) {
			return &Hidden{p.Path, g.Line}
		}
	}
	f, err := os.Open(p.Path)
	if err != nil {
		return nil // who searches cannot either; or it is a file
	}
	defer f.Close()
	for {
		all, err := f.ReadDir(256)
		for _, e := range all {
			if s.seen++; s.seen > mostFiles || s.seen%256 == 0 && time.Now().After(s.until) {
				return &Hidden{Line: s.line}
			}
			if next := named(p, e.Name()); !e.IsDir() {
				for _, g := range s.globs {
					if g.Hits(next) {
						return &Hidden{next.Path, g.Line}
					}
				}
				if len(s.twins) == 0 {
					continue
				}
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			next := below(p, info)
			if e.IsDir() {
				if h := s.in(next); h != nil {
					return h
				}
			} else if l, ok := s.twins[whereis.ID(info, next.Path)]; ok {
				return &Hidden{next.Path, l}
			}
		}
		if err != nil || len(all) == 0 {
			return nil
		}
	}
}

// reason is err without the path in front, which is not the one that was asked for.
func reason(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}
