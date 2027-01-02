// Package access says what may be read and what may be written (Lesson 118).
//
// Until now each way to a file had a rule of its own: read_file kept to the working
// directory, a command was asked about if a name in it looked like a key, a patch if it
// was a patch. Nowhere could anybody write "config/secrets.yaml is not to be read".
//
// A Profile is that place: a table of paths, and next to each deny, read or write. This
// package is the reading of it, and no more. It opens nothing and asks nobody. Package
// whereis turns a path into a Place, which is which file it is and which folders it is in;
// Judge goes from the file up through those folders, and the first that has a line says.
//
// So it is files that are compared, not names: README.md and readme.md, /tmp and
// /private/tmp, a link and what it leads to have one answer, for they are one file.
package access

import "slices"

// Mode is what may be done with what a line is about.
type Mode string

const (
	Deny  Mode = "deny"  // neither read nor written, whoever says yes
	Read  Mode = "read"  // read, and written only if somebody agrees
	Write Mode = "write" // both
)

// Allows says whether m lets somebody do what: Read, or Write.
func (m Mode) Allows(what Mode) bool { return m == Write || m == Read && what == Read }

// over is the order of the lines about one place: deny, then write, then read. Codex's
// FileSystemAccessMode has the same.
func (m Mode) over() int { return slices.Index([]Mode{Read, Write, Deny}, m) }

// Kind is who keeps to a profile.
type Kind string

const (
	// Managed: kcodex does. Its own tools ask the table, and, from Lesson 120 on, a command
	// runs in a cage that is built from it.
	Managed Kind = "managed"
	// Disabled: nobody does. Everything may be read and written.
	Disabled Kind = "disabled"
	// External: somebody else does, from outside: all of kcodex runs in a container, say. It
	// looks like Disabled from here, and is not the same to whoever reads it: there is a
	// cage, and to build another in it may not even be possible.
	External Kind = "external"
)

// Profile is what a session may touch.
type Profile struct {
	Name string
	Kind Kind // "": Managed
	// Files is the table. Which line comes first does not matter. What no line is about is
	// not to be touched: an empty table denies everything.
	Files []Line
	// Network: commands may use the network. If not, one may all the same that somebody agreed to, unless Offline:
	// somebody wrote that there is to be none, and that stands like a line that denies. Lesson 120.
	Network, Offline bool
	// Roots are more folders that Workspace stands for, besides those the session works in: absolute, or
	// beginning with ~. Lesson 119.
	Roots []string
	// Partial: it says what is taken away, and no more. What no line is about is not shut, but for another
	// table to say: this is one of several (door.Permissions.Limits). Lesson 119.
	Partial bool
	// By is who wrote it, if it is not the user who chose it: a project's config file, or the admin's.
	// Lesson 119.
	By string
}

// Holds says whether there is anything in p to keep to.
func (p Profile) Holds() bool { return p.Kind != Disabled && p.Kind != External }

// Everywhere says whether a line of p is about the whole disk. If not, and if p is not Partial, all that no line of it
// is about is shut.
func (p Profile) Everywhere() bool {
	return slices.ContainsFunc(p.Files, func(l Line) bool { return l.Sub == "" && (l.At == Root || l.At == "/") })
}

// Shuts says whether p has something that nobody can agree to.
func (p Profile) Shuts() bool {
	return p.Holds() && (!p.Partial && !p.Everywhere() || slices.ContainsFunc(p.Files, func(l Line) bool { return l.Mode == Deny }))
}

// The names a line may begin with in the place of a path: the same profile is then good on
// another machine, and in another project.
const (
	Root      = ":root"            // the whole disk
	Workspace = ":workspace_roots" // each folder the session works in
	TmpDir    = ":tmpdir"          // $TMPDIR, if it is set
	SlashTmp  = ":slash_tmp"       // /tmp
	// Minimal is what programs need to start: for the cage to say what that is. No path is
	// judged by it.
	Minimal = ":minimal"
)

// Line is one line of the table.
type Line struct {
	// At is an absolute path, one that begins with ~, or one of the names.
	At string `json:"at"`
	// Sub is a path, or for Deny a pattern, below At. "": At itself. With everything below it, either way.
	Sub  string `json:"sub,omitempty"`
	Mode Mode   `json:"mode"`
	// From is where it is written, for whoever wants it changed: the file, and the line in it. "": it is
	// kcodex's own. Lesson 119.
	From string `json:"from,omitempty"`
	// In, if not "", is the folder that Workspace stands for in this line: a project's line is about the
	// folder that has the project's config in it, and not about the one kcodex was started in. Lesson 119.
	In string `json:"in,omitempty"`
	// Nth is how late it was said, of all that one and the same person says: a place can be written in more ways
	// than one, and of two lines about it the later counts. 0: they were all said at once. Lesson 119.
	Nth int `json:"nth,omitempty"`
}

// Over says whether l counts, and not o, if they turn out to be about one place: deny always does, then the
// one that was said later; and of what was said at once, write before read, as in Codex.
func (l Line) Over(o Line) bool {
	if l.Nth != o.Nth && (l.Mode == Deny) == (o.Mode == Deny) {
		return l.Nth > o.Nth
	}
	return l.Mode.over() > o.Mode.over()
}

// Where is what l is about, in one piece: ":workspace_roots/docs".
func (l Line) Where() string {
	switch {
	case l.Sub == "":
		return l.At
	case l.At == "/":
		return l.At + l.Sub
	}
	return l.At + "/" + l.Sub
}

func (l Line) String() string { return l.Where() + " = " + string(l.Mode) }

// Default is the profile a session has that was given none: read anything, write where it
// works, and in the folders for what is thrown away. It denies nothing: a file whose name
// says that there is a key in it is asked about (Lesson 111), and who wants more than that
// writes a line. Codex's :workspace has the same lines.
func Default() Profile {
	return Profile{Name: ":workspace", Files: []Line{
		{At: Root, Mode: Read},
		{At: Workspace, Mode: Write},
		{At: SlashTmp, Mode: Write},
		{At: TmpDir, Mode: Write},
	}}
}

// The profiles that come with kcodex. Nobody can write one of these names over theirs: what begins with a
// colon is kcodex's, and who reads :read-only in a config knows what that is. Lesson 119.
const (
	ReadOnly   = ":read-only"
	Writes     = ":workspace" // Default
	FullAccess = ":danger-full-access"
)

// BuiltIn is the profile of that name that comes with kcodex, and whether there is one.
func BuiltIn(name string) (Profile, bool) {
	switch name {
	case ReadOnly:
		return Profile{Name: name, Files: []Line{{At: Root, Mode: Read}}}, true
	case Writes:
		return Default(), true
	case FullAccess:
		return Profile{Name: name, Kind: Disabled, Network: true}, true
	}
	return Profile{}, false
}

// ID is which file or folder something is, whatever it is called. "": it is not there.
type ID string

// Step is a folder on the way to a file, or the file.
type Step struct {
	Name string
	// Also are its other names in that folder, if the one asked for may not be how the disk
	// spells it. A pattern is tried on all of them.
	Also []string
	ID   ID
}

// Place is where a path leads, with no link left in it: the root of the disk first, the thing
// itself last. From the first step that is not there, none is.
type Place struct {
	Path  string
	Steps []Step
	// Links are the links that were followed to get here. Who takes one of them away has the path lead somewhere
	// else, or nowhere, and a line about it with it.
	Links []ID
	// Via is where those links are, in the same order: a cage goes by paths. Lesson 120.
	Via []string
}

// by says whether p is one of the links that lead to q.
func (p Place) by(q Place) bool {
	id := p.Steps[len(p.Steps)-1].ID
	return id != "" && slices.Contains(q.Links, id)
}

// there is the number of steps of p that are there.
func (p Place) there() int {
	n := slices.IndexFunc(p.Steps, func(s Step) bool { return s.ID == "" })
	if n < 0 {
		return len(p.Steps)
	}
	return n
}

// on is the last step of p that is what q is, or -1: how deep in p the line stands that is
// about q. strict: a name that is not there yet is the same only if it is written the same.
//
// It is the last, and need not be at the same depth in both: on macOS /System/Volumes/Data/tmp
// is a second way to a folder, and no link.
func (p Place) on(q Place, strict bool) int {
	n := q.there()
	if n == 0 {
		return -1
	}
	rest := q.Steps[n:]
	for i := p.there() - 1; i >= 0; i-- {
		if p.Steps[i].ID != q.Steps[n-1].ID {
			continue
		}
		if len(rest) == 0 {
			return i
		}
		// What is to be made below q is in p only if p is not there from the same folder on.
		if i != p.there()-1 || len(p.Steps)-1-i < len(rest) {
			return -1
		}
		for k, s := range rest {
			if name := p.Steps[i+1+k].Name; name != s.Name && (strict || !SameName(name, s.Name)) {
				return -1
			}
		}
		return i + len(rest)
	}
	return -1
}

// Entry is a line, and a place on this disk that it is about.
type Entry struct {
	Line
	Place Place
	// Glob is what has to fit below Place, if the line has a pattern.
	Glob *Glob
	// Kept, if not "", is the name of a kept folder that leads here: .git may be a file that says
	// where the repository is, or a link. kcodex puts such an entry in, and it only ever takes away: what
	// another line lets be written is not, here and below, if that line is not about this very place.
	Kept string
}

// Kept are names of folders that are not written in, wherever they are in a folder that may be:
// what is in them has other programs run something. .git has hooks, and a config that names
// programs (Lesson 112); .kcodex and .codex have rules and settings; .agents has skills; .aws may
// name a program that fetches the key. They are kept whether they are there or not: who makes the
// first one writes what will be read next. Codex keeps the same but for .kcodex
// (PROTECTED_METADATA_PATH_NAMES), and only right below the folder that may be written.
var Kept = []string{".git", ".kcodex", ".agents", ".codex", ".aws"}

// Verdict is the answer to whether something may be read, or written, and what says so.
type Verdict struct {
	What Mode `json:"what"` // what was asked: Read or Write
	OK   bool `json:"ok,omitempty"`
	// Path is where it is.
	Path string `json:"path"`
	// Line is the line that says so. If Nothing, there is none.
	Line    Line `json:"line"`
	Nothing bool `json:"nothing,omitempty"`
	// But are the lines that let something be had in what Line denies. Who reads only that config is denied takes
	// config/app.yaml to be denied too, and never asks.
	But []Line `json:"but,omitempty"`
	// Kept is the kept folder that is why it is not to be written, though Line lets it.
	Kept string `json:"kept,omitempty"`
	// Names, if more than one, is how many names the file has: what is written to it is written under
	// all of them, and where the others are, and what the table says there, nobody can tell. So it is not
	// OK, unless somebody agrees.
	Names int `json:"names,omitempty"`
	// Lost is why nobody can tell where the path leads. Then it is not OK.
	Lost string `json:"lost,omitempty"`
}

// Final says whether a yes of anybody's changes nothing about v. That it may be read and not
// written, somebody can overrule, this once. What is denied, or not in the table at all, they
// cannot: who wrote the table can.
func (v Verdict) Final() bool {
	return !v.OK && (v.Nothing || v.Lost != "" || v.Line.Mode == Deny)
}

// Judge says whether what is at p may be read, or written, by the table.
//
// A pattern is tried first, and no line goes before it: it is there for what may turn up
// anywhere, and a line that lets a folder be written knows nothing of that. Of the other lines
// the one that is nearest to the file says, and of several about one place the one that is Over the
// others. What may be written by that is not, if there is a kept folder on the way down from
// there. A link that what is not to be written is found by is as little to be written: config/key = deny
// is about the file it leads to, and with the link gone it would be about nothing.
func Judge(table []Entry, p Place, what Mode) Verdict {
	v := Verdict{What: what, Path: p.Path, Nothing: true}
	at, by := -1, Place{}
	for _, e := range table {
		leads := what == Write && !e.Mode.Allows(Write) && p.by(e.Place)
		switch {
		case e.Kept != "":
		case e.Glob != nil:
			if e.Hits(p) || leads {
				return Verdict{What: what, Path: p.Path, Line: e.Line}
			}
		default:
			// What takes something away does so if the two may be one; what gives, if they surely are.
			i := p.on(e.Place, e.Mode.Allows(what))
			if leads {
				i = len(p.Steps) - 1
			}
			if i > at || i >= 0 && i == at && e.Over(v.Line) {
				at, by, v.Line, v.Nothing = i, e.Place, e.Line, false
			}
		}
	}
	v.OK = at >= 0 && v.Line.Mode.Allows(what)
	if at >= 0 && v.Line.Mode == Deny {
		v.But = opens(table, by)
	}
	if !v.OK || what != Write {
		return v
	}
	for i, s := range p.Steps[at+1:] {
		v.Kept = kept(s.Name)
		for _, e := range table {
			if e.Kept != "" && v.Kept == "" && p.on(e.Place, false) == at+1+i {
				v.Kept = e.Kept
			}
		}
		if v.Kept != "" {
			v.OK = false
			break
		}
	}
	return v
}

func kept(name string) string {
	for _, k := range Kept {
		if SameName(name, k) {
			return k
		}
	}
	return ""
}

// Hits says whether e's pattern fits p, or a folder that p is in.
func (e Entry) Hits(p Place) bool {
	i := p.on(e.Place, false)
	return i >= 0 && e.Glob.Match(p.Steps[i+1:])
}

// Under says whether what e's pattern fits may be in the folder p: for that, somebody has to look at
// what there is.
func (e Entry) Under(p Place) bool { return e.Place.In(p) || p.In(e.Place) }

// There says whether what e is about is there.
func (e Entry) There() bool { return e.Place.there() == len(e.Place.Steps) }

// In says whether p is what q is, or is in it.
func (p Place) In(q Place) bool { return p.on(q, false) >= 0 }
