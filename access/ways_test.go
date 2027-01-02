package access_test

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
)

// TestWays: a pattern in pieces, for whoever has to write it in a language of their own.
func TestWays(t *testing.T) {
	show := func(g *access.Glob) string {
		var ways []string
		for _, way := range g.Ways() {
			var names []string
			for _, n := range way {
				if n.Deep {
					names = append(names, "DEEP")
					continue
				}
				var b strings.Builder
				for _, p := range n.Pieces {
					switch {
					case p.Any:
						b.WriteString("<any>")
					case !p.One():
						b.WriteString(p.Text)
					case p.Spans == nil:
						b.WriteString("<one>")
					default:
						b.WriteString("<")
						if p.Not {
							b.WriteString("not ")
						}
						for _, s := range p.Spans {
							fmt.Fprintf(&b, "%c-%c", s[0], s[1])
						}
						b.WriteString(">")
					}
				}
				names = append(names, b.String())
			}
			ways = append(ways, strings.Join(names, " / "))
		}
		return strings.Join(ways, " | ")
	}
	for glob, want := range map[string]string{
		"**/*.env":    "DEEP / <any>.env",
		"a/**/z":      "a / DEEP / z",
		"*.{pem,key}": "<any>.pem | <any>.key",
		"app/[id]/x":  "app / <i-id-d> / x",
		"[!a-c]1":     "<not a-c>1",
		"[]x]?":       "<]-]x-x><one>",
		`\*\[a\]`:     "*[a]",
		"日记/[一-三].md": "日记 / <一-三>.md",
	} {
		g, err := access.NewGlob(glob)
		if err != nil {
			t.Fatal(err)
		}
		if got := show(g); got != want {
			t.Errorf("%s: %s, want %s", glob, got, want)
		}
	}
}

// TestMayEnd: it never says no of what fits; and it is there to say no of nearly all the rest.
func TestMayEnd(t *testing.T) {
	r := rand.New(rand.NewPCG(120, 1))
	from := func(all []string, n int) string {
		var b strings.Builder
		for range n {
			b.WriteString(all[r.IntN(len(all))])
		}
		return b.String()
	}
	fits, said := 0, 0
	for range 200_000 {
		text := from([]string{"a", "B", "é", "e\u0301", "k", "\u212a", ".", "*", "?", "[ab]", "[!a]", `\*`, "{a,b.}", "**/"}, 1+r.IntN(4))
		g, err := access.NewGlob(text)
		if err != nil {
			continue
		}
		name := from([]string{"a", "b", "A", "é", "É", "e\u0301", "K", "\u212a", ".", "*", "[ab]"}, 1+r.IntN(4))
		match, may := g.Match([]access.Step{{Name: name}}), g.MayEnd(name)
		if match && !may {
			t.Fatalf("%q fits %q, and may not", name, text)
		}
		if match {
			fits++
		}
		if !may {
			said++
		}
	}
	if fits < 1000 || said < 1000 {
		t.Errorf("%d fit, %d were said no to: nothing was tried", fits, said)
	}
}
