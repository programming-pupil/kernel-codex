package cage_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/whereis"
)

var (
	walks = flag.Int("walks", 60, "how many tables TestWalk makes up")
	first = flag.Int("first", 0, "the seed of the first")
)

// TestMain is also the program that is put into the cages: it tries what stands on its stdin, and says what came of it.
func TestMain(m *testing.M) {
	if os.Getenv("CAGE_TEST_TRY") != "" {
		try()
		return
	}
	if os.Getenv("CAGE_TEST_BARE") != "" {
		in := bufio.NewScanner(os.Stdin)
		in.Scan()
		file := in.Text()
		in.Scan()
		fmt.Println(strings.Join(bare(file, in.Text()), " "))
		return
	}
	if os.Getenv("CAGE_TEST_HERE") != "" {
		fmt.Println(cage.Here().Err)
		return
	}
	os.Exit(m.Run())
}

// tried is what came of one path, if anything but that the system let it.
type tried struct{ Path, Read, Write string }

func try() {
	out := json.NewEncoder(os.Stdout)
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		var path string
		if err := json.Unmarshal(in.Bytes(), &path); err != nil {
			panic(err)
		}
		_ = out.Encode(tried{path, tryRead(path), tryWrite(path)})
	}
}

func tryRead(path string) string {
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		if _, err = f.Readdirnames(1); errors.Is(err, syscall.ENOTDIR) || err != nil && !errors.Is(err, fs.ErrPermission) {
			_, err = f.Read(make([]byte, 1))
			if err != nil && !errors.Is(err, fs.ErrPermission) {
				err = nil // the end of it, or a folder with nothing in it
			}
		}
	}
	return says(err)
}

// tryWrite changes nothing: a file that is there is opened and not written, one that is not is made and removed.
func tryWrite(path string) string {
	info, err := os.Stat(path)
	switch {
	case err == nil && info.IsDir():
		path = filepath.Join(path, "zz-new")
		defer os.Remove(path)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
		}
		return says(err)
	case err == nil:
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err == nil {
			f.Close()
		}
		return says(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		f.Close()
		os.Remove(path)
	}
	return says(err)
}

func says(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, syscall.EPERM):
		return "EPERM"
	case errors.Is(err, fs.ErrNotExist):
		return "ENOENT"
	}
	return err.Error()
}

// here is this machine's cages, or the test is skipped: in a sandbox of somebody else's there are none. In CI that is
// no reason (TestHere).
func here(t *testing.T) cage.System {
	t.Helper()
	s := cage.Here()
	if s.Err != nil {
		t.Skip(s.Err)
	}
	return s
}

// before is what stands before a command for it to run by p. All that these tests give to the system comes from here,
// so none of it is over the limit; and if Args does not see to that any more, it is not given to the system either, for
// all of this machine has to live with what comes of it.
func before(t *testing.T, p *cage.Plan) []string {
	t.Helper()
	args, err := here(t).Args(p)
	must(t, err)
	var paths []string
	for _, a := range args[3 : len(args)-1] {
		_, path, _ := strings.Cut(a, "=")
		paths = append(paths, path)
	}
	if s := tooMuch(args[2], paths); s != "" || args[1] != "-p" {
		t.Fatalf("not run: %s", s)
	}
	return args
}

// in tries paths in the cage of p.
func in(t *testing.T, p *cage.Plan, paths []string) []tried {
	t.Helper()
	var args []string
	if p != nil {
		args = before(t, p)
	}
	self, err := os.Executable()
	must(t, err)
	args = append(args, self)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = []string{"CAGE_TEST_TRY=1"}
	var list strings.Builder
	for _, path := range paths {
		b, _ := json.Marshal(path)
		list.Write(append(b, '\n'))
	}
	var errs strings.Builder
	cmd.Stdin, cmd.Stderr = strings.NewReader(list.String()), &errs
	out, err := cmd.Output()
	if err != nil {
		rules := ""
		if p != nil {
			rules, _, _ = p.Rules(true)
		}
		t.Fatalf("%v: %s\n%s", err, errs.String(), rules)
	}
	var all []tried
	for line := range strings.Lines(string(out)) {
		var r tried
		must(t, json.Unmarshal([]byte(line), &r))
		all = append(all, r)
	}
	if len(all) != len(paths) {
		t.Fatalf("%d answers to %d paths", len(all), len(paths))
	}
	return all
}

// names are what files and folders are called in the walk: what a rule could trip over.
var odd = []string{"a", "B", "c d", `q"t`, "(p)", "[id]", "$x", "é", "密", "x\ny", `b\s`, "a.env", "b.key", ".git", ".GIT", "node", "P0", "#", ";", "'", "ß", "=", "*"}

var patterns = []string{"**/*.env", "*.key", "**/?.key", "**/[a-c].*", "**/[!a]*.key", "node/**/*.key", "**/{a,b}.env", "**/é*", "**/密", "**/[id]", "**/(p)", `**/q"t`, "*/*/B", "**/???.env", "**/[é密]", "a*/**/c d"}

// TestWalk makes up tables and files, and asks about each file twice: the door, and the system, from inside. They are to
// say the same. That is what a cage is for: one that lets more is a hole, and one that lets less breaks what somebody
// was told would work.
func TestWalk(t *testing.T) {
	here(t)
	seeds := *walks
	if testing.Short() {
		seeds = min(seeds, 10)
	}
	saw := map[string]int{}
	for i := range seeds {
		seed := uint64(*first + i)
		r := rand.New(rand.NewPCG(seed, 120))
		for _, kind := range []cage.Kind{cage.Look, cage.Agreed, cage.Whole} {
			walk(t, r, kind, seed%12 == 7, fmt.Sprintf("seed %d, %s", seed, kind), saw)
		}
		if t.Failed() {
			break
		}
	}
	t.Log(saw)
	if seeds < 40 {
		return // too few to have come by everything
	}
	for _, want := range []string{"no cage", "read let", "read shut", "write let", "write shut", "pattern", "link", "twin", "kept", "kept, not there", "not there", "limit", "nothing said", "two names", "name outside", "many", "heap", "all but", "rows", "rows, in one rule"} {
		if saw[want] == 0 {
			t.Errorf("never came by %q", want)
		}
	}
}

// walk does it once. rows: with so many lines that one rule is about several of them.
func walk(t *testing.T, r *rand.Rand, kind cage.Kind, rows bool, at string, saw map[string]int) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	odd, two := odd, twoCases(t, top)
	if two {
		odd = slices.Concat(odd, []string{"A", "b", "p0", "É", "Node"})
	}
	dir := top + "/w " + odd[r.IntN(len(odd))]
	pick := func(from []string) string { return from[r.IntN(len(from))] }
	paths := []string{dir, top + "/out"}
	folders := []string{dir}
	must(t, os.MkdirAll(dir, 0o700))
	must(t, os.WriteFile(top+"/out", []byte("x"), 0o600))
	for range 24 {
		path := filepath.Join(pick(folders), pick(odd))
		if _, err := os.Lstat(path); err == nil {
			continue
		}
		switch n := r.IntN(10); {
		case n < 4:
			must(t, os.Mkdir(path, 0o700))
			folders = append(folders, path)
		case n < 8:
			must(t, os.WriteFile(path, []byte("x"), 0o600))
		case n < 9:
			if to := pick(paths); os.Symlink(to, path) == nil && strings.HasPrefix(path, to) {
				os.Remove(path) // round and round
				continue
			}
		default:
			to, err := filepath.EvalSymlinks(pick(paths)) // on Linux a link gets another name itself, and here what it leads to does
			if err != nil || os.Link(to, path) != nil {
				continue
			}
		}
		paths = append(paths, path)
	}
	for range 10 { // and what is not there
		paths = append(paths, filepath.Join(pick(folders), pick(odd)), filepath.Join(pick(folders), pick(odd), pick(odd)))
	}
	many, heap := r.IntN(12) == 0, r.IntN(12) == 0
	if many { // more folders than are named one by one, each with something in it that a pattern fits
		for i := range 210 {
			path := fmt.Sprintf("%s/many/%d/in/x.env", dir, i)
			must(t, os.MkdirAll(filepath.Dir(path), 0o700))
			must(t, os.WriteFile(path, []byte("x"), 0o600))
			if i%30 == 0 {
				paths = append(paths, path, filepath.Dir(path), filepath.Dir(path)+"/y")
			}
		}
	}
	if heap { // more outside than is looked at there
		for i := range 400 {
			must(t, os.MkdirAll(fmt.Sprintf("%s/heap/%d", top, i), 0o700))
		}
		must(t, os.WriteFile(top+"/heap/7/b.key", []byte("x"), 0o600))
		paths = append(paths, top+"/heap/7/b.key")
		if os.Link(top+"/heap/7/b.key", dir+"/heaped") == nil { // it has a name here, and nobody finds it: the plan says so
			saw["heap"]++
		}
	}
	if rows {
		for i := range 90 {
			path := filepath.Join(pick(folders), pick(odd)+pick([]string{"", "", "é.pub", ".key", strconv.Itoa(i)}))
			if _, err := os.Lstat(path); err != nil {
				if r.IntN(2) == 0 {
					must(t, os.Mkdir(path, 0o700))
					folders = append(folders, path)
				} else {
					must(t, os.WriteFile(path, []byte("x"), 0o600))
				}
				paths = append(paths, path)
			}
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	table := func(name string) access.Profile {
		p := access.Profile{Name: name, Network: r.IntN(2) == 0, Offline: r.IntN(4) == 0}
		if r.IntN(5) > 0 {
			p.Files = append(p.Files, access.Line{At: access.Root, Mode: []access.Mode{access.Read, access.Read, access.Write}[r.IntN(3)]})
		}
		lines := 1 + r.IntN(6)
		if rows {
			lines = 40 + r.IntN(40)
			p.Files = append(p.Files, access.Line{At: access.Workspace, Mode: access.Write}, access.Line{At: access.Workspace, Sub: "**/*é.*", Mode: access.Deny}, access.Line{At: access.Workspace, Sub: "**/?.key", Mode: access.Deny})
		}
		for range lines {
			mode := []access.Mode{access.Deny, access.Read, access.Write}[r.IntN(3)]
			l := access.Line{At: access.Workspace, Mode: mode}
			switch path := pick(paths); {
			case r.IntN(4) == 0 && (!rows || r.IntN(4) == 0):
				l.Sub, l.Mode = pick(patterns), access.Deny
			case path != dir && within(path, dir):
				if l.Sub = path[len(dir)+1:]; strings.ContainsAny(l.Sub, `*?[{\`) { // as somebody has to write it who means that very file
					l.Sub, l.Mode = regexp.MustCompile(`[*?[{\\]`).ReplaceAllString(l.Sub, `\$0`), access.Deny
				}
			case path == top+"/out":
				l.At = path
			}
			p.Files = append(p.Files, l)
		}
		if many {
			p.Files = append(p.Files, access.Line{At: access.Workspace, Sub: "**/*.env", Mode: access.Deny})
		}
		if heap {
			p.Files = append(p.Files, access.Line{At: top, Sub: "**/*.key", Mode: access.Deny}, access.Line{At: top + "/heap", Mode: access.Deny})
		}
		return p
	}
	var limits []access.Profile
	for range r.IntN(3) {
		l := table("limit")
		l.Partial = r.IntN(3) > 0
		limits = append(limits, l)
	}
	own := table("own")
	if len(limits) > 0 && r.IntN(6) == 0 { // somebody lets all, and the admin takes a little away: nobody keeps .git then
		own = access.Profile{Name: "all", Kind: access.Disabled, Network: true}
		saw["all but"]++
	}
	d, err := door.New(own, door.Setting{Roots: []string{dir}}, limits...)
	must(t, err)
	p := cage.Of(d, kind)
	switch {
	case p == nil:
		saw["no cage"]++
	case p.Alike != nil:
		saw["many"]++
	case heap && !slices.Contains(p.Unseen, top+"/heap"):
		t.Fatalf("%s: nothing is said of what was not looked through: %q", at, p.Unseen)
	}
	if p != nil {
		if _, _, err := p.Rules(false); err != nil && rows { // then no command runs, and there is nothing to compare
			saw["rows, too many"]++
			return
		}
		if rules, _ := limited(t, p, at); rows {
			saw["rows"]++
			if slices.ContainsFunc(expression.FindAllString(rules, -1), func(s string) bool { return strings.Contains(s, "|") }) {
				saw["rows, in one rule"]++
			}
		}
	}
	d = d.Now()
	spots, letters := d.Spots(), map[string][2]bool{}
	said, there := map[string][2]access.Verdict{}, map[string]bool{} // before anything is tried: what is made where it must not be removed stays there
	for _, path := range paths {
		_, err := os.Lstat(path)
		there[path] = err == nil
		said[path] = [2]access.Verdict{d.Ask(path, access.Read), d.Ask(path, access.Write)}
		letters[path] = [2]bool{otherLetters(kind, spots, said[path][0], access.Read), otherLetters(kind, spots, said[path][1], access.Write)}
	}
	for i, got := range in(t, p, paths) {
		path := paths[i]
		for n, a := range []struct {
			what access.Mode
			got  string
		}{{access.Read, got.Read}, {access.Write, got.Write}} {
			v := said[path][n]
			ok := v.OK
			switch {
			case kind == cage.Agreed:
				ok = !v.Final()
			case kind == cage.Look && a.what == access.Write:
				ok = false
			case v.Names > 0: // it is written under all of its names, and the system knows but this one
				saw["two names"]++
				continue
			}
			if v.Path == top+"/out" && severalNames(v.Path) { // no line finds it, and the plan knows
				if saw["name outside"]++; a.got == "" && !ok && p != nil && len(p.Elsewhere) == 0 { // if it is shut by this name alone, that is no hole
					t.Fatalf("%s: %s has a name elsewhere, and the plan says nothing of it: %s: %+v, and the system lets it", at, path, a.what, v)
				}
				continue
			}
			note(saw, d, path, a.what, v, ok)
			if a.got == "ENOENT" && a.what == access.Read || a.got != "" && a.got != "EPERM" {
				continue // there is nothing to read, or to write to
			}
			if a.got == "" && !ok && letters[path][n] {
				saw["in other letters"]++
				continue
			}
			if two && p != nil && (a.got == "") != ok && (!there[path] || a.got != "") && takenForAnother(p, v.Path) {
				saw["taken for another"]++
				continue
			}
			if (a.got == "") != ok {
				rules, params := "", []string(nil)
				if p != nil {
					rules, params, _ = p.Rules(true)
				}
				t.Fatalf("%s: %s %q: the door says %v (%+v), the system %q\n%s\n%q", at, a.what, path, ok, v, a.got, rules, params)
			}
		}
	}
}

func note(saw map[string]int, d *door.Door, path string, what access.Mode, v access.Verdict, ok bool) {
	if ok {
		saw[string(what)+" let"]++
	} else {
		saw[string(what)+" shut"]++
	}
	info, err := os.Lstat(path)
	switch {
	case v.Line.Sub != "" && v.Line.Mode == access.Deny:
		saw["pattern"]++
	case v.Kept != "" && err == nil:
		saw["kept"]++
	case v.Kept != "":
		saw["kept, not there"]++
	case v.Nothing && !v.OK:
		saw["nothing said"]++
	}
	switch {
	case err != nil:
		saw["not there"]++
	case info.Mode()&fs.ModeSymlink != 0:
		saw["link"]++
	case severalNames(path) && !ok && v.Line.Mode == access.Deny:
		saw["twin"]++
	}
	if len(d.Tables()) > 1 {
		saw["limit"]++
	}
}

// otherLetters says whether a line gives what v does not, for the line has the name in other letters, .GIT for .git, and
// nothing is there yet. The door does not guess that the two will be one file, until they are; the system knows, and once
// it is made the door says so too.
func otherLetters(kind cage.Kind, spots []door.Spot, v access.Verdict, what access.Mode) bool {
	if _, err := os.Lstat(v.Path); err == nil {
		return false
	}
	return slices.ContainsFunc(spots, func(s door.Spot) bool {
		of := s.Read
		if what == access.Write {
			of = s.Write
		}
		gives := of.OK || kind == cage.Agreed && !of.Final()
		return gives && len(v.Path) >= len(s.Path) && v.Path[:len(s.Path)] != s.Path && strings.EqualFold(v.Path[:len(s.Path)], s.Path) &&
			(len(v.Path) == len(s.Path) || v.Path[len(s.Path)] == '/')
	})
}

// twoCases says whether the disk that dir is on has both a and A. Few of a Mac do, and there the system is told what may
// be done with one and does it with the other.
func twoCases(t *testing.T, dir string) bool {
	must(t, os.WriteFile(dir+"/case", nil, 0o600))
	defer os.Remove(dir + "/case")
	_, err := os.Lstat(dir + "/CASE")
	return err != nil
}

// takenForAnother says whether the system may say something else of path, where no link is on the way, than the door does, on a disk that has both a and
// A: no, for what is denied to one it denies to the other, and of two it lets neither (TestDoubles). Yes it may say only
// where nothing is there yet, next to what is called the same.
func takenForAnother(p *cage.Plan, path string) bool {
	return whereis.Double(path, map[string]bool{}) || slices.ContainsFunc(p.Places, func(s cage.Place) bool { return calledAs(path, s.Path) }) ||
		slices.ContainsFunc(p.Patterns, func(e access.Entry) bool { return calledAs(path, e.Place.Path) })
}

// calledAs says whether path is called as of is, or is in what is, but for small and big letters.
func calledAs(path, of string) bool {
	a, b := strings.Split(path, "/"), strings.Split(of, "/")
	return len(a) >= len(b) && !slices.Equal(a[:len(b)], b) && slices.EqualFunc(a[:len(b)], b, access.SameName)
}

func severalNames(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && whereis.Names(info) > 1
}

func within(path, dir string) bool { return strings.HasPrefix(path, dir+"/") }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
