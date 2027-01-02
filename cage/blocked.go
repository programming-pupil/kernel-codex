package cage

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// Blocked is what a cage kept a program from, as far as can be told from what it wrote. The system tells the program
// "Operation not permitted", and tells nobody else; the program says so, or says something else, or nothing.
//
// The same words come from a system that would have said no without any cage. So they are where to look, and not what
// it goes by: of each file that is named next to them the plan is asked, and only what it shuts was kept from the
// program by it. Codex goes by the words: seven of them, in what any command wrote that did not end well
// (sandboxing/src/denial.rs).
type Blocked struct {
	Files []File
	// Moved are folders and links that it could not call something else, or move, or remove: they are to stay
	// (Plan.Stay), and nothing in the tables says so of them.
	Moved []string
	// Network: it tried to reach something, and there is no network.
	Network bool
	// Inner: it tried to make a cage of its own, and one in a cage cannot.
	Inner bool
	// Programs are those that it could not start, for they run as somebody else, as ps does: macOS lets none of them
	// run in any cage.
	Programs []string
}

// File is one that it was kept from: from reading it, or only from writing it.
type File struct {
	Path string // as the program said it
	What access.Mode
	By   access.Verdict
}

// Any says whether it is anything.
func (b Blocked) Any() bool {
	return len(b.Files)+len(b.Moved)+len(b.Programs) > 0 || b.Network || b.Inner
}

// The words of the system for what it does not let, as shells, C, Go, Python and node pass them on; and those for a
// name that nobody can look up, and an address that nobody can reach: for what they really ran into, they do not say.
var (
	notPermitted = regexp.MustCompile(`(?i)operation not permitted|\bEPERM\b`)
	noNetwork    = regexp.MustCompile(`(?i)could not resolve host|nodename nor servname|ENOTFOUND|EAI_AGAIN|no such host|name resolution|(couldn't|failed to|could not|can't) connect to|network is unreachable|ConnectionError|dial (tcp|udp)|connect EPERM|(listen|bind)\b.*(operation not permitted|EPERM)`)
	moving       = regexp.MustCompile(`(?i)renam|\bmov|\bmv\b|unlink|\brm\b|rmdir|remov|->`)
	quoted       = regexp.MustCompile("'([^']+)'|\"([^\"]+)\"|`([^`]+)`")
)

// most is how much of each it looks for: one is enough to know what it is about.
const most = 5

// Blocked reads text, which a program in the cage of p wrote, that began in dir, "" for the one kcodex is in; d is
// what p was made of. failed: the program is over, and did not end well.
//
// What a program that ended well wrote is what it was asked for: cat app.log prints "connection refused" out of a log,
// and git log what somebody wrote of a server. So that there is no network, and that a file is only to be read, is said
// of one that failed, and that a folder is to stay. Of a file that nobody can agree to it is said in any case, for cat KEY | head ends well.
func (p *Plan) Blocked(text, dir string, failed bool, d *door.Door) (b Blocked) {
	if p == nil {
		return b
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	b.Inner = failed && strings.Contains(text, "sandbox_apply: Operation not permitted")
	b.Network = failed && !p.Network && noNetwork.MatchString(text)
	for line := range strings.Lines(text) {
		if len(line) > 4096 || !notPermitted.MatchString(line) || len(b.Files) >= most {
			continue
		}
		p.line(&b, line, dir, failed, d)
	}
	return b
}

// line adds to b what one line is about, if that is something.
func (p *Plan) line(b *Blocked, line, dir string, failed bool, d *door.Door) {
	who, rest := speaker(line, dir)
	about := func(word string, ran bool) bool {
		// It did run, so if the line is about that file at all, somebody could not read it. That it is not to be written
		// is true of any program, and not what this is about.
		if f, ok := p.shuts(word, dir, d); ok && (failed || f.By.Final()) && (!ran || f.What == access.Read) {
			if !slices.ContainsFunc(b.Files, func(o File) bool { return o.By.Path == f.By.Path }) {
				b.Files = append(b.Files, f)
			}
			return true
		}
		name, ok := asSomebodyElse(word)
		if ok = ok && !slices.Contains(b.Programs, name); ok {
			b.Programs = append(b.Programs, name)
		}
		return ok
	}
	all := words(rest)
	if slices.ContainsFunc(all, func(word string) bool { return about(word, false) }) {
		return
	}
	if failed && moving.MatchString(line) {
		for _, word := range all {
			if path, ok := p.stays(word, dir); ok {
				if !slices.Contains(b.Moved, path) {
					b.Moved = append(b.Moved, path)
				}
				return
			}
		}
	}
	if who != "" {
		about(who, true)
	}
}

// lineNumber is where in a script it is: build.sh:3.
var lineNumber = regexp.MustCompile(`:\d+$`)

// speaker is the program that wrote line, if it was started by its path and says so first: /bin/sh: src/a: Operation not
// permitted; /opt/build.sh: line 3: src/a: and so on. What the line is about comes after that. Else it is "".
func speaker(line, dir string) (who, rest string) {
	who, rest, ok := strings.Cut(line, ": ")
	if who = lineNumber.ReplaceAllString(who, ""); !ok || !strings.ContainsRune(who, filepath.Separator) {
		return "", line
	}
	path := who
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return "", line
	}
	return who, rest
}

// stays says whether word is a folder, or a link, that is to stay, and which.
func (p *Plan) stays(word, dir string) (string, bool) {
	if !filepath.IsAbs(word) {
		word = filepath.Join(dir, word)
	}
	info, err := os.Lstat(word)
	if err != nil {
		return "", false
	}
	i := slices.IndexFunc(p.Stay, func(path string) bool {
		o, err := os.Lstat(path)
		return err == nil && os.SameFile(info, o)
	})
	if i < 0 {
		return "", false
	}
	return p.Stay[i], true
}

// words are what in line may be a path: what stands in quotes, each word, and, for a name
// with a space in it, what stands between two colons.
func words(line string) (all []string) {
	for _, m := range quoted.FindAllStringSubmatch(line, -1) {
		all = append(all, m[1]+m[2]+m[3])
	}
	for word := range strings.FieldsSeq(line) {
		all = append(all, strings.Trim(word, `'"():,`))
	}
	for part := range strings.SplitSeq(line, ": ") {
		all = append(all, strings.TrimSpace(part))
	}
	return slices.DeleteFunc(all, func(s string) bool { return s == "" || s == "." || s == "/" })
}

// shuts says whether word is a file that the plan shuts. A program may be in another folder than it began in, as go test
// is in each package's: then word is the end of a path, and is taken for that of a place that is shut.
func (p *Plan) shuts(word, dir string, d *door.Door) (File, bool) {
	path := word
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, word)
	}
	if _, err := os.Lstat(path); err == nil || strings.ContainsRune(word, filepath.Separator) {
		if f, ok := p.asks(path, d); ok {
			f.Path = word
			return f, true
		}
	}
	if filepath.IsAbs(word) {
		return File{}, false
	}
	end := word
	for strings.HasPrefix(end, "../") || strings.HasPrefix(end, "./") {
		_, end, _ = strings.Cut(end, "/")
	}
	for _, at := range p.Places {
		if at.shut() && end != "" && strings.HasSuffix(at.Path, string(filepath.Separator)+end) {
			f, ok := p.asks(at.Path, d)
			f.Path = word
			return f, ok
		}
	}
	if len(p.Patterns) > 0 && strings.Contains(end, ".") {
		if v := d.Ask(filepath.Join(dir, end), access.Read); !v.OK && v.Line.Mode == access.Deny && v.Line.Sub != "" {
			return File{Path: word, What: access.Read, By: v}, true
		}
	}
	return File{}, false
}

// asks asks the door about path, and says what of that the plan goes by.
func (p *Plan) asks(path string, d *door.Door) (File, bool) {
	for _, what := range []access.Mode{access.Read, access.Write} {
		v := d.Ask(path, what)
		shut := !v.OK && v.Names == 0
		switch {
		case p.Kind == Agreed:
			shut = v.Final()
		case p.Kind == Look && what == access.Write:
			shut = true
		}
		if shut && v.Lost == "" {
			return File{Path: path, What: what, By: v}, true
		}
	}
	return File{}, false
}

// asSomebodyElse says whether word is a program that runs as another user than the one who starts it.
func asSomebodyElse(word string) (string, bool) {
	dirs := []string{""}
	if !strings.ContainsRune(word, filepath.Separator) {
		dirs = []string{"/bin", "/usr/bin", "/usr/sbin", "/sbin"}
	}
	for _, dir := range dirs {
		if info, err := os.Stat(filepath.Join(dir, word)); err == nil && info.Mode().IsRegular() && info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
			return filepath.Base(word), true
		}
	}
	return "", false
}
