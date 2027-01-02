// Package cage has the system keep a program to what may be read and written (Lesson 120).
//
// The door (Lesson 118) is asked by kcodex, about the files that kcodex opens, and about those a command names. What
// a program opens once it runs, nobody asks anybody about: a test reads config/secrets.yaml, and there is no word
// of that in go test. The system sees it, for each file is opened by asking the system; and the system can be told
// beforehand, for one program and all it starts, what to say no to. That is a cage.
//
// A Plan is what it is to be told, the same on every system: places, patterns, names that are to stay, network or
// none. It is made of the tables and of nothing else, so that the cage and the door say the same. How the system is
// told is the system's: macOS reads rules (seatbelt.go).
package cage

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Kind is how much of the tables a cage holds a program to. That depends on who let it run.
type Kind string

const (
	// Look is for a command that nobody was asked about, because all it does is look (Lesson 111). It reads what the
	// tables let be read, and writes nothing, and has no network: so if the list is wrong about it, or a file was
	// swapped after it was looked at, nothing comes of it.
	Look Kind = "look"
	// Agreed is for one that somebody let run: the user, now or from now on, or a rule of theirs. A yes opens what
	// the tables only let be read. What nobody's yes opens (access.Verdict.Final) is shut, and all else is as if
	// there was no cage. Where the tables have no such line, there is none.
	Agreed Kind = "agreed"
	// Whole is all of the tables, to the letter.
	Whole Kind = "whole"
)

// Plan is what a cage is to hold.
type Plan struct {
	Kind Kind
	// Places are what the lines are about, those near the top of the disk first: of two that a file is in, the
	// later counts.
	Places []Place
	// Patterns deny what fits them, wherever it is, and whatever a place says.
	Patterns []access.Entry
	// Stay are files and folders that are not to be moved away, nor removed. What is denied is denied where it is;
	// with the folder around it called something else, it would be somewhere else.
	Stay []string
	// Alike are folders that stay as well, and what is around them: there are too many to name each.
	Alike []Alike
	// Network: it has one.
	Network bool
	// Programs says that what programs need to start may be read, whatever the places say (access.Minimal).
	Programs bool
	// Starts are files of kcodex's own that the program reads as it starts, and that the tables shut: what the
	// user's shell set up, say, which it is given anyway.
	Starts []string
	// Terminal says that the program gets the terminal that kcodex was started in, and not one of its own.
	Terminal bool

	// What the plan does not hold, or not to the letter, for somebody to be told.

	// Short: there are more files than kcodex looked at, or more names of them than it gives to the system. A denied
	// file may have a second name that the plan does not know of, and what fits a pattern could be moved to where it
	// does not.
	Short bool
	// Elsewhere are files that are denied and have a name more, which kcodex did not find where the session works: what
	// a line says of them, it does not say of that.
	Elsewhere []string
	// Unseen are folders that are denied, outside of where the session works, and that were not looked through: what is
	// in there may have a name where it does.
	Unseen []string
	// Wider are patterns with more in them than the system is given. They deny more than they say.
	Wider []access.Entry
	// Doubles are where a line lets more than is let around it, and the system would let as much in another folder, or
	// with another file, that it takes for this one. So it lets no more here either.
	Doubles []string
}

// double says whether there is another that the system takes for path. macOS compares what a rule says with what a file
// is called, and there Docs is docs, on a disk that has both too: a rule that lets one be read lets the other be read.
// What a rule shuts it shuts for both, which is more than was said, and not less.
var double = func(path string, known map[string]bool) bool {
	return runtime.GOOS == "darwin" && whereis.Double(path, known)
}

// Place is a file, or a folder with all there is in it.
type Place struct {
	Path        string
	Read, Write bool
	// Kept: folders called as access.Kept says are not written in, if they are in here.
	Kept bool
	// By is what says so, for whoever wants to know.
	By access.Verdict

	place  access.Place // which one it is: .GIT is .git, and no text says so
	file   bool         // nothing is in it
	double bool         // nothing is let here that is not let around it (Plan.Doubles)
}

// Of is the plan for a program of that kind by what d says. nil: there is nothing to hold it to.
func Of(d *door.Door, kind Kind) *Plan {
	if d == nil {
		return nil
	}
	p := &Plan{Kind: kind, Patterns: d.Patterns(), Programs: d.Minimal()}
	// Folders called .git and the like are kept where a table keeps them: one that only takes away does not, and that
	// of somebody who has no limits does not either.
	keeps := slices.ContainsFunc(d.Tables(), func(t door.Table) bool { return !t.Partial && t.Holds() })
	on, final := d.Network()
	switch kind {
	case Agreed:
		p.Network = !final
	case Whole:
		p.Network = on
	}
	spots := d.Spots()
	found := d.Find(spots, kind == Look)
	for _, s := range append(spots, p.few(found.Names)...) {
		at := Place{Path: s.Path, Read: s.Read.OK, Write: s.Write.OK, By: s.Read, place: s.Place}
		if s.Read.OK {
			at.By = s.Write
		}
		if info, err := os.Lstat(s.Path); err == nil {
			at.file = info.Mode().IsRegular()
		}
		switch kind {
		case Look:
			at.Write = false
		case Agreed:
			at.Read, at.Write = !s.Read.Final(), !s.Write.Final()
		case Whole:
			at.Kept = at.Write && keeps
		}
		p.Places = append(p.Places, at)
	}
	slices.SortStableFunc(p.Places, func(a, b Place) int { return len(a.place.Steps) - len(b.place.Steps) })
	if kind == Agreed && p.Network && len(p.Patterns) == 0 && !slices.ContainsFunc(p.Places, Place.shut) {
		return nil
	}
	p.Places, p.Short, p.Elsewhere, p.Unseen = slimmer(p.Places), p.Short || found.Short, found.Elsewhere, found.Unseen
	known := map[string]bool{}
	for i := range p.Places {
		at := &p.Places[i]
		if at.double = (at.Read || at.Write) && double(at.Path, known); !at.double {
			continue
		}
		if around := last(p.Places[:i], at.place); around == nil || at.Read && !around.Read || at.Write && !around.Write {
			p.Doubles = append(p.Doubles, at.Path)
		}
	}
	for _, e := range p.Patterns {
		if slices.ContainsFunc(e.Glob.Ways(), func(way []access.Name) bool { _, exact := given(e, way); return !exact }) {
			p.Wider = append(p.Wider, e)
		}
	}
	if kind != Look { // where nothing is written, nothing is moved
		p.stay(found.Fits)
	}
	return p
}

// few is names without those that a pattern denies anyway, and no more than the system is given.
func (p *Plan) few(names []door.Spot) (all []door.Spot) {
	var paths []string
	for _, s := range names {
		if !slices.ContainsFunc(p.Patterns, func(e access.Entry) bool { return e.Hits(s.Place) }) {
			all, paths = append(all, s), append(paths, s.Path)
		}
	}
	for len(all) > mostNames || size(paths) > mostOfThem {
		all, paths, p.Short = all[:len(all)-1], paths[:len(all)-1], true
	}
	return all
}

func (at Place) shut() bool { return !at.Read || !at.Write }

// slimmer is places without those that say what the one around them says. Under a folder that is kept each says it
// for itself.
func slimmer(places []Place) (all []Place) {
	for _, at := range places {
		if around := last(all, at.place); around == nil || around.Read != at.Read || around.Write != at.Write || at.Write && !around.Kept && at.Kept || around.Kept && slices.ContainsFunc(at.place.Steps, func(s access.Step) bool { return isKept(s.Name) }) {
			all = append(all, at)
		}
	}
	return all
}

func isKept(name string) bool {
	return slices.ContainsFunc(access.Kept, func(k string) bool { return access.SameName(k, name) })
}

// last is the place that says what may be done at p; nil: none does. A file says so for itself only: one that is the
// same file under another name needs a rule of its own, for the system is told names.
func last(places []Place, p access.Place) *Place {
	for i := len(places) - 1; i >= 0; i-- {
		if !places[i].file && p.In(places[i].place) {
			return &places[i]
		}
	}
	return nil
}

func depth(path string) int {
	return strings.Count(strings.TrimSuffix(path, string(filepath.Separator)), string(filepath.Separator))
}

// stay finds what is not to be moved: all that is around a place where less is let than around it, and that place; and
// what is around what fits a pattern.
func (p *Plan) stay(fits []string) {
	add := func(path string) {
		for ; depth(path) > 0; path = filepath.Dir(path) {
			if i, ok := slices.BinarySearch(p.Stay, path); !ok {
				p.Stay = slices.Insert(p.Stay, i, path)
			}
		}
	}
	for i, at := range p.Places {
		if i == 0 {
			continue
		}
		// What may be written is to stay too: the next command's cage is made of where the line leads then, and
		// it might be a link by that time.
		if at.shut() || p.Kind == Whole {
			add(at.Path)
			for _, link := range at.place.Via {
				add(link)
			}
		}
	}
	folders := make([]string, len(fits))
	for i, path := range fits {
		folders[i] = filepath.Dir(path)
	}
	slices.Sort(folders)
	if folders = slices.Compact(folders); len(folders) > mostFolders || size(folders) > mostOfThem {
		p.Alike = alike(folders)
		folders = []string{p.Alike[0].In}
	}
	for _, dir := range folders {
		add(dir)
	}
	for _, e := range p.Patterns {
		for _, link := range e.Place.Via {
			add(link)
		}
	}
}
