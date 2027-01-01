package execpolicy

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
)

// TestCheck: what Check says is what codex execpolicy check says: the second of each pair is
// what its README and its tests have (codex-rs/execpolicy, v0.172.0).
func TestCheck(t *testing.T) {
	p, err := Read("a.rules", `
prefix_rule(["git", "status"])
prefix_rule(["git"], "prompt", justification = "look first")
prefix_rule(["npm", ["i", "install"]], "forbidden")
prefix_rule(["Make"], canonical_matching = True)
prefix_rule(["gh"])
host_executable(name = "git", paths = ["/usr/bin/git"])
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args    []string
		resolve bool
		want    string
		comes   Decision
	}{
		{[]string{"git", "status", "-s"}, false, `[{"matchedPrefix":["git","status"],"decision":"allow"},{"matchedPrefix":["git"],"decision":"prompt","justification":"look first"}]`, Prompt},
		{[]string{"npm", "install", "x"}, false, `[{"matchedPrefix":["npm","install"],"decision":"forbidden"}]`, Forbidden},
		{[]string{"npm"}, false, `null`, ""},
		{[]string{"make", "x"}, false, `[{"matchedPrefix":["make"],"decision":"allow"}]`, Allow},
		{[]string{"/usr/bin/git", "status"}, false, `null`, ""},
		{[]string{"/usr/bin/git", "status"}, true, `[{"matchedPrefix":["git","status"],"decision":"allow","resolvedProgram":"/usr/bin/git"},{"matchedPrefix":["git"],"decision":"prompt","resolvedProgram":"/usr/bin/git","justification":"look first"}]`, Prompt},
		{[]string{"/tmp/git", "status"}, true, `null`, ""},
		{[]string{"/tmp/gh"}, true, `[{"matchedPrefix":["gh"],"decision":"allow","resolvedProgram":"/tmp/gh"}]`, Allow},
		{[]string{"./gh"}, true, `null`, ""},
		{nil, true, `null`, ""},
	} {
		found, comes := p.Check(tt.args, tt.resolve)
		got, err := json.Marshal(found)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tt.want || comes != tt.comes {
			t.Errorf("%q, %v: %s, %q\nwant %s, %q", tt.args, tt.resolve, got, comes, tt.want, tt.comes)
		}
	}
	if found, comes := (*Policy)(nil).Check([]string{"ls"}, true); found != nil || comes != "" {
		t.Errorf("no rules: %v, %q", found, comes)
	}
}

// Lesson 117: whether one rule is about all that another is about. A table says what that means, and then
// it is tried: what it says of two rules, no command may say otherwise.
func TestCovers(t *testing.T) {
	rule := func(words string) *Rule {
		var r Rule
		for w := range strings.FieldsSeq(words) {
			r.Pattern = append(r.Pattern, strings.Split(w, "|"))
		}
		return &r
	}
	anyCase := func(r *Rule) *Rule { r.AnyCase = true; return r }
	for _, c := range []struct {
		a, b  *Rule
		whole bool
	}{
		{rule("make"), rule("make test"), true},
		{rule("make"), rule("make"), true},
		{rule("make test"), rule("make"), false},
		{rule("make test"), rule("make build"), false},
		{rule("git push|pull"), rule("git push"), true},
		{rule("git push|pull"), rule("git pull|push origin"), true},
		{rule("git push"), rule("git push|pull"), false},
		{rule("git"), rule("/usr/bin/git"), false}, // the file is another one, for all anybody knows
		{anyCase(rule("git push")), rule("git push"), true},
		{rule("git push"), anyCase(rule("git push")), false},
	} {
		if got := c.a.Covers(c.b); got != c.whole {
			t.Errorf("%s covers %s: %v", c.a, c.b, got)
		}
	}

	rnd := rand.New(rand.NewPCG(117, 1))
	words := []string{"git", "make", "push", "pull", "test", "-v"}
	random := func(most int, choices bool) *Rule {
		r := &Rule{Decision: Allow, AnyCase: rnd.IntN(8) == 0}
		for range 1 + rnd.IntN(most) {
			these := []string{words[rnd.IntN(len(words))]}
			for choices && rnd.IntN(3) == 0 {
				these = append(these, words[rnd.IntN(len(words))])
			}
			r.Pattern = append(r.Pattern, these)
		}
		return r
	}
	covers, runs := 0, 0
	for range 20_000 {
		a, b := random(3, true), random(3, true)
		line := random(4, false)
		args, _ := line.Commands(1)
		if rnd.IntN(4) == 0 {
			args[0][0] = strings.ToUpper(args[0][0])
		}
		if !a.Covers(b) {
			continue
		}
		covers++
		if (&Policy{Rules: []*Rule{b}}).Allow(args[0]) != nil {
			if runs++; (&Policy{Rules: []*Rule{a}}).Allow(args[0]) == nil {
				t.Fatalf("%s covers %s, and lets %q not run", a, b, args[0])
			}
		}
	}
	if covers < 500 || runs < 50 {
		t.Errorf("of 20000 tries one rule covered the other in %d, and a command ran in %d: too few", covers, runs)
	}
}

func TestCommands(t *testing.T) {
	r := &Rule{Pattern: [][]string{{"git"}, {"push", "pull"}, {"a", "b", "c"}}}
	all, ok := r.Commands(6)
	var got []string
	for _, args := range all {
		got = append(got, Words(args))
	}
	if want := "git push a, git push b, git push c, git pull a, git pull b, git pull c"; !ok || strings.Join(got, ", ") != want {
		t.Errorf("%v: %s", ok, strings.Join(got, ", "))
	}
	if all, ok := r.Commands(5); ok {
		t.Errorf("there are more than 5: %q", all)
	}
}
