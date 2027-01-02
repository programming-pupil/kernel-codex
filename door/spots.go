package door

import (
	"cmp"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Spot is a place that a line of some table is about, and what all of the tables together say of it.
type Spot struct {
	access.Place
	Read, Write access.Verdict
}

// Spots are the tables in one: each place that any of them has a line about, once, with what comes of asking all
// of them about it, and the top of the disk. Those nearer to the top come first, so that whoever goes through them
// and has the later one count does as the tables do: between two of them on the way down to a file, no table
// changes its mind.
//
// Three things are not in it, for they are about names and not about places: what fits a pattern (Patterns),
// access.Kept, and the other names of a file that is denied (Find). Lesson 120.
func (d *Door) Spots() []Spot {
	if d == nil {
		return nil
	}
	d = d.Now()
	var all []Spot
	add := func(p access.Place, err error) {
		if err != nil {
			return
		}
		if i := slices.IndexFunc(all, func(s Spot) bool { return s.Path == p.Path }); i >= 0 {
			all[i].Via = append(slices.Clip(all[i].Via), p.Via...) // each of them leads there
			return
		}
		all = append(all, Spot{p, d.judge(p, nil, p.Path, access.Read), d.judge(p, nil, p.Path, access.Write)})
	}
	add(whereis.Of(string(filepath.Separator)))
	for _, t := range d.tables {
		for _, e := range t.entries {
			if e.Glob == nil {
				add(e.Place, nil)
			}
		}
	}
	for _, dir := range d.at.Also {
		add(whereis.Of(dir))
	}
	slices.SortStableFunc(all, func(a, b Spot) int {
		return cmp.Or(cmp.Compare(len(a.Steps), len(b.Steps)), cmp.Compare(a.Path, b.Path))
	})
	return all
}

// Patterns are the lines with a pattern in them: each denies what fits it below its Place, and no other line lets
// it. Lesson 120.
func (d *Door) Patterns() (all []access.Entry) {
	for _, t := range d.Tables() {
		for _, e := range t.entries {
			if e.Glob != nil && !slices.ContainsFunc(all, func(o access.Entry) bool {
				return o.Place.Path == e.Place.Path && o.Glob.String() == e.Glob.String()
			}) {
				all = append(all, e)
			}
		}
	}
	return all
}

// Minimal says whether all of the tables let be read what programs need to start: access.Minimal, or all there is.
func (d *Door) Minimal() bool {
	top, err := whereis.Of(string(filepath.Separator))
	return err == nil && !slices.ContainsFunc(d.Tables(), func(t Table) bool {
		return !d.say(t, top, access.Read).OK && !slices.ContainsFunc(t.Files, func(l access.Line) bool { return l.At == access.Minimal })
	})
}

// Network says whether all of the tables let commands use the network; and if not, whether nobody can say
// otherwise.
func (d *Door) Network() (on, final bool) {
	if d == nil {
		return true, false
	}
	on = true // a profile that holds nothing back holds that back neither
	for _, t := range d.tables {
		on, final = on && t.Network, final || t.Offline
	}
	return on, final
}

// Found is what is on the disk now that the tables say something of by more than its place.
type Found struct {
	// Fits is what fits a pattern: a folder stands for all there is in it.
	Fits []string
	// Names are the other names of files that a line is about, where the session works, and all names of those that fit
	// a pattern or are in a folder that is denied, with what the tables say of each: a file is the same file by any
	// name.
	Names []Spot
	// Elsewhere is one name each of those such files that are not to be read and have more names than were found: the
	// others are not where the session works, or Short.
	Elsewhere []string
	// Short: there was more to look at than is looked at, so there may be more of all of it.
	Short bool
	// Unseen are folders that are denied, outside of where the session works, and that were not looked through: what is
	// in there may have another name where it does.
	Unseen []string
}

// The most that Find looks at, in all: a big project, with what its package manager put there, and no longer than
// somebody waits who has just said yes. Then it says so (Found.Short). In a hurry it is what the door itself looks at
// for a file with two names (mostTwins), which is asked before every command. Outside of where the session works it is
// little, for each folder: ~/.ssh is, and ~/Library is none of our business.
const (
	mostFound    = 200_000
	mostFindTime = 2 * time.Second
	mostOutside  = 300
)

// Find looks for it, where the session works, and in no more of the disk than that (lookIn). For patterns, that is a
// walk through the project, by what things are called and no more. If a file that a line is about has more names than
// one, it takes another, which has to look at each file. With no pattern, and no such file, there is none. Lesson 120.
func (d *Door) Find(spots []Spot, hurry bool) (s Found) {
	if d == nil {
		return s
	}
	d = d.Now()
	w := walker{until: time.Now().Add(mostFindTime), most: mostFound}
	if hurry {
		w.most = mostTwins
	}
	type name struct {
		in   access.ID
		name string
	}
	type file struct {
		path  string // one of them
		names int    // it has
		found []name
		shut  bool // it is not to be read
	}
	files := map[access.ID]*file{}
	several := func(info fs.FileInfo, err error, path string, shut bool) *file {
		if err != nil || !info.Mode().IsRegular() || whereis.Names(info) < 2 {
			return nil
		}
		id := whereis.ID(info, path)
		if files[id] == nil {
			files[id] = &file{path: path, names: whereis.Names(info)}
		}
		files[id].shut = files[id].shut || shut
		return files[id]
	}
	id := func(p access.Place, up int) access.ID {
		if i := len(p.Steps) - 1 - up; i >= 0 {
			return p.Steps[i].ID
		}
		return ""
	}
	each := func(p access.Place, e fs.DirEntry, shut bool) bool {
		if e.Type().IsRegular() {
			info, err := e.Info()
			if f, n := several(info, err, p.Path, shut), (name{id(w.at, 0), e.Name()}); f != nil && !slices.Contains(f.found, n) {
				f.found = append(f.found, n)
			}
		}
		return true
	}
	where := d.works()
	outside := func(p access.Place) bool { return !slices.ContainsFunc(where, p.In) }
	// through goes through each of tops, and says which of those outside it did not come to the end of.
	through := func(tops []access.Place, show func(access.Place, fs.DirEntry) bool) (unseen []string) {
		for _, top := range apart(tops) {
			if !outside(top) {
				w.in(top, show)
				continue
			}
			all := w // show looks at w
			w = walker{until: w.until, most: mostOutside, short: asks(top, d.at.Home)}
			if w.in(top, show); w.short {
				unseen = append(unseen, top.Path)
			}
			w = all
		}
		return unseen
	}
	var tops, denied []access.Place // denied: folders, and what is in them may have another name outside
	patterns := d.Patterns()
	for _, e := range patterns {
		tops = append(tops, d.lookIn(e.Place)...)
	}
	through(tops, func(p access.Place, e fs.DirEntry) (into bool) {
		if !slices.ContainsFunc(patterns, func(g access.Entry) bool { return g.Glob.MayEnd(e.Name()) && g.Hits(p) }) {
			return true
		}
		s.Fits = append(s.Fits, p.Path)
		if each(p, e, true); e.IsDir() {
			if info, err := e.Info(); err == nil {
				denied = append(denied, below(w.at, info))
			}
		}
		return false
	})
	for _, p := range spots {
		info, err := os.Lstat(p.Path)
		several(info, err, p.Path, !p.Read.OK)
	}
	for _, t := range d.tables { // each, for of what one denies and another says nothing of, the answer is that nothing is said
		for _, e := range t.entries {
			if info, err := os.Lstat(e.Place.Path); err == nil && info.IsDir() && e.Mode == access.Deny && e.Glob == nil {
				denied = append(denied, d.lookIn(e.Place)...)
			}
		}
	}
	s.Unseen = through(denied, func(p access.Place, e fs.DirEntry) bool {
		if e.Type().IsRegular() {
			if info, err := e.Info(); err != nil || whereis.Names(info) < 2 || d.judge(p, nil, p.Path, access.Read).OK {
				return false // most have one name, and a line further down may let this one be read
			}
		}
		return each(p, e, true)
	})
	if len(files) == 0 {
		s.Short = w.short
		return s
	}
	through(where, func(p access.Place, e fs.DirEntry) bool {
		if !e.Type().IsRegular() {
			return true
		}
		info, err := e.Info()
		if err != nil || whereis.Names(info) < 2 || files[whereis.ID(info, p.Path)] == nil {
			return false
		}
		each(p, e, false)
		if slices.ContainsFunc(spots, func(s Spot) bool { return s.Path == p.Path }) {
			return false
		}
		p = below(w.at, info)
		s.Names = append(s.Names, Spot{p, d.judge(p, nil, p.Path, access.Read), d.judge(p, nil, p.Path, access.Write)})
		return false
	})
	for _, p := range spots { // now that it is known what they are called: a line may say KEY for what the disk calls key
		info, err := os.Lstat(p.Path)
		f, in, called := several(info, err, p.Path, false), id(p.Place, 1), filepath.Base(p.Path)
		if f != nil && !slices.ContainsFunc(f.found, func(n name) bool { return n.in == in && access.SameName(n.name, called) }) {
			f.found = append(f.found, name{in, called})
		}
	}
	for _, f := range files {
		if f.shut && len(f.found) < f.names {
			s.Elsewhere = append(s.Elsewhere, f.path)
		}
	}
	slices.Sort(s.Elsewhere)
	s.Short = w.short
	return s
}

// works are the folders that the session works in, and the root of the project they are in.
func (d *Door) works() []access.Place {
	top, err := whereis.Of(string(filepath.Separator))
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(d.lookIn(top), func(p access.Place) bool { return p.Path == top.Path }) // it works nowhere
}

// asks says whether a Mac asks the user before a program may look into the folder p, or into one in there. Who denied
// it to the model did not mean to be asked whether kcodex may.
func asks(p access.Place, home string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	top, err := whereis.Of(home)
	if err != nil || home == "" {
		return false
	}
	if top.In(p) {
		return true
	}
	at := slices.IndexFunc(p.Steps, func(s access.Step) bool { return s.ID == top.Steps[len(top.Steps)-1].ID })
	return at >= 0 && slices.ContainsFunc([]string{"Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures"}, func(name string) bool {
		return access.SameName(p.Steps[at+1].Name, name)
	})
}

// apart is all without those that are in another.
func apart(all []access.Place) (tops []access.Place) {
	for _, p := range all {
		if !slices.ContainsFunc(tops, p.In) {
			tops = append(slices.DeleteFunc(tops, func(o access.Place) bool { return o.In(p) }), p)
		}
	}
	return tops
}

type walker struct {
	until time.Time
	most  int
	seen  int
	at    access.Place // the folder it is in
	short bool         // it did not come to the end
}

// openDir is os.Open, and a test sees what is listed.
var openDir = os.Open

// in shows all there is in dir, which comes with a place that has no ID yet, and goes into the folders that show wants
// it to.
func (w *walker) in(dir access.Place, show func(access.Place, fs.DirEntry) (into bool)) {
	if w.short {
		return
	}
	f, err := openDir(dir.Path)
	if err != nil {
		return // whoever runs as the user cannot look into it either
	}
	defer f.Close()
	for !w.short {
		all, err := f.ReadDir(256)
		for _, e := range all {
			if w.seen++; w.seen > w.most || w.seen%256 == 0 && time.Now().After(w.until) {
				w.short = true
				return
			}
			w.at = dir
			p := named(dir, e.Name())
			if !show(p, e) || !e.IsDir() {
				continue
			}
			if info, err := e.Info(); err == nil {
				w.in(below(dir, info), show)
			}
		}
		if err != nil || len(all) == 0 {
			return
		}
	}
}
