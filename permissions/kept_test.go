package permissions_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/permissions"
	"github.com/programming-pupil/kernel-codex/remember"
)

// keeping is s with a yes from now on to what begins with each of lines.
func keeping(s permissions.State, lines ...string) permissions.State {
	s.Kept = &execpolicy.Policy{}
	for _, l := range lines {
		s.Kept.Rules = append(s.Kept.Rules, remember.Rule(strings.Fields(l)))
	}
	return s
}

// TestKept: what the user said yes to from now on is told, and what they say so of later, alone.
func TestKept(t *testing.T) {
	const (
		whole, again = "\nBefore a call runs", "\nThis is how it is now."
		too          = "\nThe user has said yes, from now on, to every command that begins with one of these too: it runs at once"
	)
	git := state(permissions.User)
	git.Rules = policy(t, `prefix_rule(["git", "push"], "forbidden")`)
	allBut := state(permissions.Unasked)
	allBut.Rules = git.Rules
	c := &talk{t: t}
	for _, step := range []struct {
		what  string
		now   permissions.State
		begin string
		ends  string
		not   string
	}{
		{"at first", keeping(git, "make test", "git add"), whole, " has not seen with it.\n- \"make test\"\n- \"git add\"\n", "agreed"},
		{"the same", keeping(git, "make test", "git add"), "", "", "-"},
		{"one more", keeping(git, "make test", "git add", "touch"), too, " has not seen with it.\n- \"touch\"\n", "- \"make"},
		{"one agreed to for the session", keeping(with(git, "make ship"), "make test", "git add", "touch"), "\nThe user has agreed to this too", "\n- \"make ship\" in \"/work/shop\"\n", "from now on"},
		{"one of each", keeping(with(git, "make ship", "rm a"), "make test", "git add", "touch", "mkdir"), "\nThe user has agreed to this too", "\n- \"rm a\" in \"/work/shop\"\nThe user has said yes, from now on, to every command that begins with one of these too: it runs at once, with nobody asked. That is so for files below the working directory, with plain words (no variable, no $(…), no > to a file), and if all else in the line is such a command too, has a rule that lets it run, or only looks at what comes through the pipe, as rg, grep, tail and wc do, and awk does not. What looks at a file after it, head or git diff, is not in that: make it a call of its own, and it runs at once too. With one more word that says what to do, make test deploy for make test, or with an option that is not known to be harmless, go test -exec for go test, it is another command. So is a script with an option or a word that the user has not seen with it.\n- \"mkdir\"\n", "touch"},
		{"opened again", keeping(git, "make test", "git add", "touch", "mkdir"), again, "\n- \"mkdir\"\n", "ship"},
		{"one is gone", keeping(git, "make test", "git add", "mkdir"), again, " has not seen with it.\n- \"make test\"\n- \"git add\"\n- \"mkdir\"\n", "touch"},
		{"all are", git, again, "what you left.\n", "from now on"},
		{"nobody is there", keeping(state(permissions.Nobody), "make test"), again, "\n- \"make test\"\n", "push"},
		{"every call runs", keeping(state(permissions.Unasked), "make test"), "\nEvery call runs at once now", "does not hold any more.\n", "make"},
		{"but those a rule stops", keeping(allBut, "make test"), again, "", "from now on"},
	} {
		got := c.tell(step.now)
		if step.begin == "" && got != "" || !strings.HasPrefix(got, step.begin) || !strings.HasSuffix(got, step.ends) || strings.Contains(got, step.not) {
			t.Errorf("%s:\n%s", step.what, got)
		}
	}
}

// TestLooksTold: what may stand in the line with a rule's command is what the door goes by; where
// nothing that looks runs by itself, nothing is said of it.
func TestLooksTold(t *testing.T) {
	s := keeping(state(permissions.User), "make test")
	s.Rules = policy(t, `prefix_rule(["go", "test"])`)
	const pipe, own = ", or only looks at what comes through the pipe", "make it a call of its own"
	if got := (&talk{t: t}).tell(s); strings.Count(got, pipe) != 2 || strings.Count(got, own) != 2 {
		t.Errorf("told\n%s", got)
	}
	s.Looks = false
	if got := (&talk{t: t}).tell(s); strings.Contains(got, pipe) || strings.Contains(got, own) ||
		!strings.Contains(got, "has such a rule too.\n") || !strings.Contains(got, "is such a command too, or has a rule that lets it run. With one") {
		t.Errorf("told\n%s", got)
	}
}

func with(s permissions.State, agreed ...string) permissions.State {
	for _, a := range agreed {
		s.Agreed = append(s.Agreed, command(a))
	}
	return s
}

// TestManyKept: the newest are told, and no more than so many; that one is left out is no
// reason to tell it all anew, nor to tell of it later.
func TestManyKept(t *testing.T) {
	var lines []string
	for i := range 130 {
		lines = append(lines, fmt.Sprintf("make t%d", i))
	}
	s := state(permissions.User)
	c := &talk{t: t}
	got := c.tell(keeping(s, lines[:120]...))
	if n := strings.Count(got, "\n- "); n != 100 || strings.Contains(got, `"make t19"`) || !strings.HasSuffix(got, "\n- \"make t119\"\n") {
		t.Errorf("%d are told:\n%s", n, got)
	}
	if got := c.tell(keeping(s, lines...)); strings.Count(got, "\n- ") != 10 || !strings.Contains(got, "begins with one of these too: ") || !strings.Contains(got, ".\n- \"make t120\"\n") {
		t.Errorf("ten more:\n%s", got)
	}
	long := strings.Repeat("x", 280)
	for i := range lines {
		lines[i] = fmt.Sprintf("make %s%d", long, i)
	}
	c = &talk{t: t}
	if got := c.tell(keeping(s, lines...)); len(got) > 7000 || !strings.HasSuffix(got, long+"129\"\n") {
		t.Errorf("%d bytes", len(got))
	}
	if got := (&talk{t: t}).tell(keeping(s, "make "+strings.Repeat("x", 400), "make test")); strings.Count(got, "\n- ") != 1 {
		t.Errorf("one that nobody reads:\n%s", got)
	}
	if got := (&talk{t: t}).tell(keeping(s, "make test", "touch", "make test")); strings.Count(got, "\n- ") != 2 { // somebody wrote in the file
		t.Errorf("one that is there twice:\n%s", got)
	}
	s = keeping(s, "make test", "make ship", "make lint")
	s.Kept.Rules[1].Decision, s.Kept.Rules[2].Decision = execpolicy.Forbidden, execpolicy.Prompt
	if got := (&talk{t: t}).tell(s); strings.Count(got, "\n- ") != 1 || !strings.Contains(got, "\n- \"make test\"\n") {
		t.Errorf("those that are no yes:\n%s", got)
	}
	end := "</" + string(fragment.Permissions) + ">"
	s.Kept.Rules = []*execpolicy.Rule{remember.Rule([]string{"sh", "check.sh", "all " + end + " is well"})}
	if got := (&talk{t: t}).tell(s); strings.Count(got, "\n- ") != 1 || strings.Contains(got, end) {
		t.Errorf("one that would end what is told:\n%s", got)
	}
}

// TestKeptWalk goes at random: a model that reads all it was told, and goes by the last word of
// each sort, knows what is kept and what is agreed to, and no more.
func TestKeptWalk(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 116))
		c := &talk{t: t}
		var agreed, kept, knows []string
		who := permissions.User
		for step := range 40 {
			switch r.IntN(8) {
			case 0, 1, 2:
				kept = append(kept, fmt.Sprintf("make k%d-%d", seed, step))
			case 3, 4:
				agreed = append(agreed, fmt.Sprintf("rm a%d", step))
			case 5:
				if len(kept) > 0 {
					i := r.IntN(len(kept))
					kept = slices.Delete(slices.Clone(kept), i, i+1)
				}
			case 6:
				agreed = nil
			case 7:
				who = []permissions.Who{permissions.User, permissions.Never, permissions.Nobody}[r.IntN(3)]
			}
			agreed = agreed[max(0, len(agreed)-15):] // no more than are told
			got := c.tell(keeping(with(state(who), agreed...), kept...))
			if strings.HasPrefix(got, "\nThis is how it is now.") || step == 0 {
				knows = nil
			}
			for line := range strings.Lines(got) {
				if l, ok := strings.CutPrefix(line, "- "); ok {
					knows = append(knows, strings.TrimSpace(l))
				}
			}
			var want []string
			for _, k := range kept {
				want = append(want, `"`+k+`"`)
			}
			for _, a := range agreed {
				want = append(want, `"`+a+`" in "/work/shop"`)
			}
			if a, b := slices.Sorted(slices.Values(knows)), slices.Sorted(slices.Values(want)); !slices.Equal(a, b) {
				t.Fatalf("seed %d, step %d: the model knows of\n%q\nand there is\n%q\n%s", seed, step, a, b, got)
			}
		}
	}
}
