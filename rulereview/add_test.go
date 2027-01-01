package rulereview_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rulereview"
	"github.com/programming-pupil/kernel-codex/rulereview/reviewtest"
)

// adds are what the sheet says to add, one a line, and below them what it says cannot be.
func adds(s *rulereview.Sheet) string {
	var all []string
	for _, a := range s.Add {
		line := fmt.Sprintf("+ %s: %d in %d, %d fewer", execpolicy.Words(a.Words), a.Times, a.Sessions, a.Fewer)
		if a.Alone != a.Fewer {
			line += fmt.Sprintf(" (%d alone)", a.Alone)
		}
		for _, l := range a.Besides {
			line += " ?" + l.Request.Text
		}
		all = append(all, line)
	}
	for _, n := range s.Not {
		line := fmt.Sprintf("- %s: %d in %d, %s", n.What, n.Times, n.Sessions, n.Why)
		if n.No != nil {
			line += fmt.Sprintf(": %s (%d since)", n.No.Request.Text, n.Since)
		}
		all = append(all, line)
	}
	return strings.Join(all, "\n")
}

// TestAdd: what the user says yes to again and again, and what of it can be a rule.
func TestAdd(t *testing.T) {
	yes := func(lines ...string) func(s *reviewtest.Session) {
		return func(s *reviewtest.Session) {
			for _, l := range lines {
				s.Run(l, reviewtest.Yes)
			}
		}
	}
	for name, c := range map[string]struct {
		do   func(w *reviewtest.World)
		want []string
	}{
		"three times, on two days": {func(w *reviewtest.World) { days(w, 1, yes("make test", "make test")); days(w, 1, yes("make test")) }, []string{"+ make test: 3 in 2, 3 fewer"}},
		"twice":                    {func(w *reviewtest.World) { days(w, 2, yes("make test")) }, nil},
		"in one session": {func(w *reviewtest.World) {
			days(w, 1, yes("make test", "make test", "make test", "make test"))
		}, nil},
		"long ago": {func(w *reviewtest.World) { days(w, 5, yes("make test")); days(w, 31, nil) }, nil},
		"whatever follows it": {func(w *reviewtest.World) {
			days(w, 1, yes("go test ./...", "go test -run TestCart ./cart"))
			days(w, 1, yes("cd web && go test ."))
		},
			[]string{"+ go test: 3 in 2, 3 fewer"}},
		"two at once": {func(w *reviewtest.World) { days(w, 3, yes("git add -A && git commit -m x")) }, []string{"+ git add: 3 in 3, 3 fewer (0 alone)", "+ git commit: 3 in 3, 3 fewer (0 alone)"}},
		"one of the two has a rule": {func(w *reviewtest.World) {
			w.Rules("allow go test ./...")
			days(w, 3, yes("go test ./cart", "go test ./... && git commit -m x"))
		}, []string{"+ git commit: 3 in 3, 3 fewer", "+ go test: 3 in 3, 3 fewer"}},
		"the second only with the first": {func(w *reviewtest.World) {
			days(w, 3, yes("make build && git push"))
		}, []string{"- git push: 3 in 3, nobody put it on the list of what one can say yes to for good"}},
		"more often first": {func(w *reviewtest.World) { days(w, 3, yes("make a", "make b")); days(w, 1, yes("make b")) }, []string{"+ make b: 4 in 4, 4 fewer", "+ make a: 3 in 3, 3 fewer"}},
		"for the session": {func(w *reviewtest.World) {
			days(w, 3, func(s *reviewtest.Session) { s.Run("make test", reviewtest.ForSession); s.Run("make test", "") })
		}, []string{"+ make test: 3 in 3, 3 fewer"}},
		"there is a rule by now": {func(w *reviewtest.World) { days(w, 3, yes("make test")); w.Rules("allow make") }, nil},
		"a rule forbids it by now": {func(w *reviewtest.World) { days(w, 3, yes("make ship")); w.Rules("forbidden make ship") },
			[]string{"- make ship: 3 in 3, a rule forbids it by now: default.rules:1"}},
		"a rule has you asked": {func(w *reviewtest.World) { w.Rules("prompt npm publish", "allow npm"); days(w, 3, yes("npm publish")) },
			[]string{"- npm publish: 3 in 3, a rule has you asked about it each time: default.rules:1"}},
		"what it was not said to": {func(w *reviewtest.World) { days(w, 3, yes("git push", "rm -rf dist", "npm publish --otp 123456")) },
			[]string{"- git push: 3 in 3, nobody put it on the list of what one can say yes to for good", "- npm publish: 3 in 3, nobody put it on the list of what one can say yes to for good", "- rm: 3 in 3, nobody put it on the list of what one can say yes to for good"}},
		"not understood": {func(w *reviewtest.World) { days(w, 2, yes("make test > out.txt", "for f in a b; do touch $f; done")) },
			[]string{"- lines of which not all is understood: 4 in 2, so nobody can say where they end"}},
		"elsewhere": {func(w *reviewtest.World) { days(w, 2, yes("touch ../a", "touch /tmp/b")) }, []string{"- what is about files outside of the project: 4 in 2, a yes from now on is for the project"}},
		"its own files": {func(w *reviewtest.World) {
			days(w, 3, yes("touch "+filepath.Join(w.Home, "rules", "default.rules")))
		}, []string{"- what changes the files kcodex itself goes by: 3 in 3, each change is asked about"}},
		"somewhere else altogether": {func(w *reviewtest.World) {
			for range 4 {
				s := w.OpenAt(filepath.Dir(w.Root))
				s.Run("make test", reviewtest.Yes)
				s.End()
			}
		}, nil},

		"asked about all the same": {func(w *reviewtest.World) {
			days(w, 3, yes("make test && head Makefile", "make a; make b; make c; make d; make e; make f"))
		}, []string{"- lines with a command in them that is asked about all the same: 3 in 3, what comes before it may put another file there",
			"- lines with many commands in them: 3 in 3, it would be too many rules at once for one yes"}},
		"said no to": {func(w *reviewtest.World) {
			days(w, 1, func(s *reviewtest.Session) { s.Run("npm run build", reviewtest.No) })
			days(w, 3, yes("npm run build"))
		}, []string{"- npm run build: 3 in 3, it would let run what you said no to: npm run build (3 since)"}},
		"said no to, longer": {func(w *reviewtest.World) {
			days(w, 3, yes("make test", "go test ./..."))
			days(w, 1, func(s *reviewtest.Session) { s.Run("go test -run TestWipe ./db", reviewtest.Stop) })
		}, []string{"+ make test: 3 in 3, 3 fewer", "- go test: 3 in 3, it would let run what you said no to: go test -run TestWipe ./db (0 since)"}},
		"said no to both at once": {func(w *reviewtest.World) { // for one of them alone that says nothing; with the other it would run
			days(w, 3, yes("make a", "make a", "make b"))
			days(w, 1, func(s *reviewtest.Session) { s.Run("make a && make b", reviewtest.No) })
		}, []string{"+ make a: 6 in 3, 6 fewer", "- make b: 3 in 3, it would let run what you said no to: make a && make b (0 since)"}},
		"said no to something next to it": {func(w *reviewtest.World) {
			days(w, 3, yes("make test"))
			days(w, 1, func(s *reviewtest.Session) {
				s.Run("make test && git push", reviewtest.No)
				s.Run("make ship", reviewtest.No)
			})
		}, []string{"+ make test: 3 in 3, 3 fewer"}},
		"in another shell": {func(w *reviewtest.World) { // what the user has rules for, runs in theirs
			days(w, 3, yes("make test"))
			days(w, 4, func(s *reviewtest.Session) { s.Shell = "sh"; s.Run("make test", reviewtest.Yes) })
		}, []string{"+ make test: 3 in 3, 3 fewer", "- commands for another shell: 4 in 4, it is for sh, and not for your shell"}},
		"in another shell, and a rule": {func(w *reviewtest.World) {
			w.Rules("allow make")
			days(w, 4, func(s *reviewtest.Session) { s.Shell = "sh"; s.Run("make test", reviewtest.Yes) })
		}, []string{"- commands for another shell: 4 in 4, it is for sh, and not for your shell"}},
		"not in the user's words": {func(w *reviewtest.World) {
			days(w, 3, func(s *reviewtest.Session) {
				s.Origins = []approval.Origin{{Text: "make test"}}
				s.Run("make test", reviewtest.Yes)
			})
		}, []string{"- what has words in it that you never said: 3 in 3, once you say them yourself, they are yours"}},
		"nobody was there": {func(w *reviewtest.World) {
			days(w, 3, yes("make test"))
			days(w, 2, func(s *reviewtest.Session) {
				s.Run("make test -C web", reviewtest.Nobody)
				s.Run("make test -k", reviewtest.Nobody)
				s.Run("make test", reviewtest.Late)
			})
		}, []string{"+ make test: 3 in 3, 5 fewer ?make test -k ?make test"}},

		"taken back": {func(w *reviewtest.World) {
			days(w, 1, func(s *reviewtest.Session) { s.Run("make test", reviewtest.FromNow) })
			_, err := remember.Remove(w.SavedPath(), []string{"make", "test"})
			if err != nil {
				panic(err)
			}
			days(w, 3, yes("make test"))
		}, []string{"- make test: 4 in 4, you said yes from now on to it on 2026-10-06, and took that back since"}},
		"the script is gone": {func(w *reviewtest.World) {
			w.Write(filepath.Join(w.Root, "tools/seed.sh"), "true\n")
			days(w, 3, yes("sh tools/seed.sh"))
			if err := os.Remove(filepath.Join(w.Root, "tools/seed.sh")); err != nil {
				panic(err)
			}
		}, []string{"- sh tools/seed.sh: 3 in 3, there is no tools/seed.sh now"}},
		"the script is where the line goes": {func(w *reviewtest.World) {
			w.Write(filepath.Join(w.Root, "web/check.sh"), "true\n")
			days(w, 3, yes("cd web && ./check.sh"))
		}, []string{"+ ./check.sh: 3 in 3, 3 fewer"}},
		"a key": {func(w *reviewtest.World) {
			w.Write(filepath.Join(w.Root, "tools/send.sh"), "true\n")
			days(w, 3, yes("sh tools/send.sh --token=made-up-0123456789"))
		}, []string{"- commands with what looks like a key in them: 3 in 3, a rule would be one more file that has it"}},
	} {
		w := world(t)
		w.Write(filepath.Join(w.Root, "web/go.mod"), "module web\n")
		c.do(w)
		got := strings.ReplaceAll(adds(review(t, w).Sheet()), filepath.Join(w.Home, "rules")+"/", "")
		if got != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, strings.Join(c.want, "\n"))
		}
	}
}

// TestSilent: sessions in which nobody was asked have a say in nothing, and the sheet says how many they are.
func TestSilent(t *testing.T) {
	w := world(t)
	days(w, 4, func(s *reviewtest.Session) { s.Yolo = true; s.Run("make test", "") })
	days(w, 1, nil)
	days(w, 2, func(s *reviewtest.Session) { s.Yolo = true; s.Script("", "make test") })
	days(w, 1, func(s *reviewtest.Session) { s.Script("", "make test"); s.Run("make test", reviewtest.Nobody) })
	s := review(t, w).Sheet()
	if s.Silent != 6 || s.Sessions != 8 || len(s.Add)+len(s.Not) != 0 || !s.First.Equal(day1.Add(24*time.Hour)) {
		t.Errorf("%+v", s)
	}
}
