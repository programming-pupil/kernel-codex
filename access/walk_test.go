package access_test

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
)

// TestJudgeWalk makes up tables, and has each path judged a second time in the plainest way there is:
// from the root of the disk down, a folder at a time, with what was said last in hand, and the patterns
// as regular expressions. Both have to say the same. It counts what it came by, and is red if there was
// not enough of it: a walk that never meets two lines about one folder says nothing about them.
func TestJudgeWalk(t *testing.T) {
	r := rand.New(rand.NewPCG(118, 1))
	names := []string{"a", "b", "docs", ".git", ".env", "c.env", "A"}
	some := func(n int) string {
		var parts []string
		for range n {
			parts = append(parts, names[r.IntN(len(names))])
		}
		return strings.Join(parts, "/")
	}
	met := map[string]int{}
	for range 20000 {
		var d disk
		for range 4 {
			d = append(d, work+"/"+some(1+r.IntN(4)))
		}
		var lines []string
		if r.IntN(3) > 0 {
			lines = append(lines, ":root = read")
		}
		if r.IntN(3) > 0 {
			lines = append(lines, ". = write")
		}
		spine := strings.Split(some(5), "/") // most lines, and most paths, are about one way down
		down := func(n int) string {
			if r.IntN(4) == 0 {
				return some(n)
			}
			return strings.Join(spine[:n], "/")
		}
		for range r.IntN(7) {
			sub, m := down(1+r.IntN(4)), []string{"deny", "read", "write"}[r.IntN(3)]
			if r.IntN(5) == 0 {
				sub, m = []string{"**/*.env", "*/.env", "docs/**/[ab]", "**/{b,.git}", "a/?"}[r.IntN(5)], "deny"
			}
			lines = append(lines, sub+" = "+m)
		}
		entries := table(t, d, lines...)
		for range 6 {
			path := work
			if n := r.IntN(5); n > 0 {
				path += "/" + down(n)
			}
			for _, what := range []access.Mode{access.Read, access.Write} {
				got := access.Judge(entries, d.at(path), what)
				ok, by := plain(d, lines, path, what, met)
				if got.OK != ok || ok && got.Line.String() != by {
					t.Fatalf("%s %s: %v by %q, the plain way %v by %q\ndisk %q\ntable %q", what, path, got.OK, got.Line, ok, by, d, lines)
				}
			}
		}
	}
	for _, what := range []string{"pattern", "pattern over a line that lets it", "two about one place", "deny, and something open in it",
		"three deep", "kept", "kept, and open by a line", "kept, and not there", "not there yet", "no line", "another size"} {
		if met[what] < 200 {
			t.Errorf("%s: %d times", what, met[what])
		}
	}
	t.Log(met)
}

// plain is the answer, and the line that lets it.
func plain(d disk, lines []string, path string, what access.Mode, met map[string]int) (ok bool, by string) {
	type said struct{ line, mode string }
	var now said
	depth, kept := 0, false
	denied := false
	so := ""
	steps := append([]string{"/"}, strings.Split(path[1:], "/")...)
	patterned := false
	for i, name := range steps {
		if i > 0 {
			so += "/" + name
		}
		at := max(so, "/")
		there := d.there(at)
		var here []said
		for _, l := range lines {
			sub, m, _ := strings.Cut(l, " = ")
			if strings.ContainsAny(sub, "*?[{") {
				from, rest := work, sub
				if first, after, _ := strings.Cut(sub, "/"); !strings.ContainsAny(first, "*?[{") {
					from, rest = work+"/"+first, after
				}
				for n := range len(at) {
					if at[n] == '/' && n > 0 && one(d, from, at[:n]) && asRegexp(rest).MatchString(at[n+1:]) {
						patterned = true
					}
				}
				continue
			}
			where := "/"
			line := access.Line{At: access.Root, Mode: access.Mode(m)}
			if sub != ":root" {
				where, line = work, access.Line{At: access.Workspace, Mode: access.Mode(m)}
				if sub != "." {
					where, line.Sub = work+"/"+sub, sub
				}
			}
			if where != at && !access.Mode(m).Allows(what) && one(d, where, at) {
				met["another size"]++
			} else if where != at {
				continue
			}
			here = append(here, said{line.String(), m})
		}
		if len(here) > 0 {
			if len(here) > 1 && slices.ContainsFunc(here, func(s said) bool { return s.mode != here[0].mode }) {
				met["two about one place"]++
			}
			if now.mode == "deny" && here[0].mode != "deny" {
				met["deny, and something open in it"]++
			}
			if depth++; depth == 4 {
				met["three deep"]++
			}
			slices.SortStableFunc(here, func(a, b said) int {
				return strings.Index("deny write read", a.mode) - strings.Index("deny write read", b.mode)
			})
			if kept && here[0].mode == "write" {
				met["kept, and open by a line"]++
			}
			now, kept = here[0], false
		} else if strings.EqualFold(name, ".git") && now.mode == "write" {
			kept = true
			met["kept"]++
			if !there {
				met["kept, and not there"]++
			}
		}
	}
	denied = now.mode == "" || now.mode == "deny"
	switch {
	case patterned:
		met["pattern"]++
		if !denied {
			met["pattern over a line that lets it"]++
		}
		return false, ""
	case now.mode == "":
		met["no line"]++
		return false, ""
	case !d.there(path):
		met["not there yet"]++
	}
	if what == access.Write {
		return now.mode == "write" && !kept, now.line
	}
	return !denied, now.line
}

// one says whether a and b are one file, or may come to be: neither is there, they would be in the same
// folder, and but for the size of the letters they are the same.
func one(d disk, a, b string) bool {
	if a == b || d.there(a) || d.there(b) || !strings.EqualFold(a, b) {
		return a == b
	}
	last := func(p string) string {
		for !d.there(p) {
			p = p[:strings.LastIndexByte(p, '/')]
		}
		return p
	}
	return last(a) == last(b)
}

var seen = map[string]*regexp.Regexp{}

// asRegexp is the pattern sub, below work, as a regular expression.
func asRegexp(sub string) *regexp.Regexp {
	if re := seen[sub]; re != nil {
		return re
	}
	s := regexp.QuoteMeta(sub)
	for _, c := range [][2]string{{`\*\*/`, `(?:[^/]+/)*`}, {`\*`, `[^/]*`}, {`\?`, `[^/]`}, {`\[ab\]`, `[ab]`}, {`\{b,\.git\}`, `(?:b|\.git)`}} {
		s = strings.ReplaceAll(s, c[0], c[1])
	}
	re := regexp.MustCompile(fmt.Sprintf("(?i)^%s$", s))
	seen[sub] = re
	return re
}
