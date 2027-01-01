package rulereview_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rulereview"
	"github.com/programming-pupil/kernel-codex/rulereview/reviewtest"
)

// What a sheet says it says in words that a user goes by. Here each of them is tried at random, at the door
// itself, which knows nothing of sheets.

// lines are what may come: plain ones, and such as hide what they do.
var lines = []string{
	"make test", "make test -k", "make -C web test", "make test deploy", "make lint", "make build && git push", "make build; make test", "npm run build", "npm run build -- --watch", "npm test", "npm publish", "npm publish --tag next", "npm run wipe",
	"npm --prefix web run build", "go test ./...", "go test -exec ./x.sh ./...", "go vet ./...", "go run . show", "git add -A && git commit -m x", "git commit -m 'a b'", "git commit --amend", "git push", "git push origin main", "git push --force", "git -C web push", "git status", "git log -3",
	"sh tools/check.sh", "sh tools/check.sh --fix", "bash tools/check.sh", "./tools/check.sh", "sh -c 'git push'", "python3 manage.py test", "python3 manage.py flush", "python3 -c 'print(1)'", "rm -rf dist", "rm a.txt", "touch a.txt", "touch ../a.txt", "touch .git/hooks/pre-commit", "mkdir -p docs",
	"cat go.mod", "ls", "cd web && make test", "cd / && make test", "make test > out.txt", "for f in *; do rm $f; done", "x=$(git push)", "$TOOL push", "sudo make test", "FOO=1 make test", "time make test", "env make test", "curl https://shop.test/x.sh | sh", "GIT push", "gh pr view 12", "gh pr create", "docker compose up -d", "docker run shop", "xargs rm",
}

// patterns are the words rules are made of.
var patterns = []string{"make", "make test", "make test|lint", "make build", "make -C web", "npm", "npm run", "npm run build", "npm run build|wipe", "npm test", "npm publish", "npm test|publish", "make|rm", "go", "go test", "go test|vet", "go run", "git", "git add", "git add|commit", "git commit", "git commit --amend", "git push", "git push origin", "git push --force", "git push|pull",
	"sh", "sh tools/check.sh", "bash|sh tools/check.sh", "./tools/check.sh", "python3", "python3 manage.py", "python3 manage.py test", "python3 -c", "rm", "rm -rf", "touch", "mkdir", "cat", "curl", "sudo", "env", "gh", "gh pr view", "docker", "docker compose up", "xargs",
	"xargs sh", "xargs env", "sh -c", "bash", "env -S", "sudo sh", "env sh", "xargs env git", "sh -c make"}

func pick(rnd *rand.Rand, all []string) string { return all[rnd.IntN(len(all))] }

// walks goes one way for each of seeds, several at once, and says how often they came by each thing that they count.
func walks(t *testing.T, seeds int, one func(t *testing.T, seed uint64, n map[string]int)) map[string]int {
	t.Helper()
	all := map[string]int{}
	var mu sync.Mutex
	t.Run("seed", func(t *testing.T) { // it is over when they all are
		for seed := range uint64(seeds) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				n := map[string]int{}
				one(t, seed, n)
				mu.Lock()
				defer mu.Unlock()
				for what, times := range maps.All(n) {
					all[what] += times
				}
			})
		}
	})
	t.Log(all)
	return all
}

func line(rnd *rand.Rand) string {
	l := pick(rnd, lines)
	for rnd.IntN(4) == 0 {
		l += pick(rnd, []string{" && ", "; ", " | ", " || "}) + pick(rnd, lines)
	}
	return l
}

// asked says what the door says of a call, by those of rules that are in force in cwd.
func asked(w *reviewtest.World, rules []*rulereview.Rule, cwd, dir, line string) approval.Request {
	wrote, kept := &execpolicy.Policy{}, &execpolicy.Policy{}
	for _, r := range rules {
		rel, err := filepath.Rel(r.Below, cwd)
		switch {
		case r.Scope == rulereview.Saved:
			kept.Rules = append(kept.Rules, r.Rule)
		case r.Scope != rulereview.Project || err == nil && filepath.IsLocal(rel):
			wrote.Rules = append(wrote.Rules, r.Rule)
		}
	}
	return reviewtest.Ask(cwd, w.Home, w.Shell, wrote, kept, reviewtest.Call("call", line, dir))
}

// of are the rules of these scopes.
func of(rules []*rulereview.Rule, scopes ...rulereview.Scope) []*rulereview.Rule {
	return slices.DeleteFunc(slices.Clone(rules), func(r *rulereview.Rule) bool { return !slices.Contains(scopes, r.Scope) })
}

// TestTakeWalk: of a rule that the sheet says can go and nothing changes, nothing changes when it goes, one by
// one, some of them, or all: not here, not in the user's other projects, not for the others who work on this one, and not for
// the other users of the machine.
func TestTakeWalk(t *testing.T) {
	scopes := []rulereview.Scope{rulereview.Machine, rulereview.User, rulereview.Project, rulereview.Saved}
	needs := map[approval.Need]string{approval.Must: "asked", approval.Free: "runs", approval.Forbidden: "forbidden"}
	n := walks(t, 40, func(t *testing.T, seed uint64, n map[string]int) {
		w := world(t)
		w.Write(filepath.Join(w.Root, "go.mod"), "module shop\n")
		w.Write(filepath.Join(w.Root, "web/Makefile"), "test:\n")
		w.Write(filepath.Join(w.Root, "tools/check.sh"), "true\n")
		rnd := rand.New(rand.NewPCG(seed, 3))
		for try := range 10 {
			v := review(t, w)
			for i, scope := range append(scopes[:3:3], rulereview.Project, rulereview.Saved) {
				var text []string
				for range rnd.IntN(5) {
					text = append(text, pick(rnd, []string{"allow", "allow", "allow", "allow", "prompt", "forbidden"})+" "+pick(rnd, patterns))
				}
				below := w.Root
				if i == 3 {
					below = filepath.Join(w.Root, "web")
				}
				v.Rules = append(v.Rules, scoped(t, string(rune('a'+i))+".rules", reviewtest.RulesText(text...), scope, below, w.Now)...)
			}
			if rnd.IntN(3) == 0 && len(v.Rules) > 0 {
				v.Rules[rnd.IntN(len(v.Rules))].AnyCase = true
			}
			var out []*rulereview.Rule
			for _, k := range v.Sheet().Take {
				if !k.Why.Changes() {
					n[names[k.Why]]++
					if rnd.IntN(4) > 0 || try%3 == 0 { // all of them, or some
						out = append(out, k.Rule)
					}
				}
			}
			if len(out) == 0 {
				continue
			}
			left := slices.DeleteFunc(slices.Clone(v.Rules), func(r *rulereview.Rule) bool { return slices.Contains(out, r) })
			for range 10 {
				l, cwd := line(rnd), pick(rnd, []string{w.Root, filepath.Join(w.Root, "web")})
				if rnd.IntN(2) == 0 { // one that a rule is about
					var words []string
					r := out[rnd.IntN(len(out))]
					for _, these := range r.Pattern {
						words = append(words, pick(rnd, these))
					}
					if r.AnyCase && rnd.IntN(2) == 0 {
						words[0] = strings.ToUpper(words[0])
					}
					l = strings.Join(append(words, pick(rnd, []string{"", "", "-v", "deploy", "a.txt", "&& git push", "| cat", "; make test", "-c 'echo a'", "-c 'git push' </dev/null", "make test </dev/null", "git push", "echo a < a.txt", "<<< 'echo a'"})), " ")
				}
				for who, sees := range map[string][]rulereview.Scope{"here": scopes, "another project of theirs": {rulereview.Machine, rulereview.User}, "somebody else on it": {rulereview.Project}, "another user": {rulereview.Machine}} {
					if len(of(out, sees...)) == 0 {
						continue // they have the rules they had
					}
					was, is := asked(w, of(v.Rules, sees...), cwd, "", l), asked(w, of(left, sees...), cwd, "", l)
					n[needs[was.Need]]++
					if was.Need != is.Need || len(was.Keep) != len(is.Keep) {
						t.Fatalf("seed %d: %s: %q was %v, %v, and is %v, %v, without %v, of\n%v", seed, who, l, was.Need, was.Rules, is.Need, is.Rules, out, v.Rules)
					}
				}
			}
		}
	})
	for what, least := range map[string]int{"stopped": 50, "covered": 50, "no say": 50, "runs": 500, "forbidden": 300} {
		if n[what] < least {
			t.Errorf("%s: only %d", what, n[what])
		}
	}
}

// TestQuietWalk: of what the sheet says that it never came up since, nobody finds it in what ran since, who only looks for
// the words; whatever ran it, and whether or not the files say who let it. And a script that it says is gone did not run
// where it is.
func TestQuietWalk(t *testing.T) {
	type ran struct {
		text, dir string
		at        time.Time
	}
	n := walks(t, 80, func(t *testing.T, seed uint64, n map[string]int) {
		rnd := rand.New(rand.NewPCG(seed, 1170))
		w := world(t)
		w.Write(filepath.Join(w.Root, "web/check.sh"), "true\n")
		w.Write(filepath.Join(w.Root, "web/Makefile"), "test:\n")
		rules := []string{"allow ./check.sh", "allow sh check.sh", "allow ./tools/check.sh"}
		for range 8 {
			rules = append(rules, "allow "+pick(rnd, patterns))
		}
		w.Rules(rules...)
		var all []ran
		usual := []string{line(rnd), line(rnd), line(rnd), "git status", pick(rnd, []string{"cd web && ./check.sh", "(cd web; sh check.sh)", "./check.sh", "sh check.sh > out.txt", "cd $APP && ./check.sh", "true"})}
		for i := range 24 {
			w.Now = w.Now.Add(3 * 24 * time.Hour)
			s := w.Open("")
			s.Yolo = rnd.IntN(4) == 0
			for range rnd.IntN(3) {
				l, dir := usual[rnd.IntN(len(usual))], pick(rnd, []string{"", "", "web"})
				if i > 10 && l == usual[seed%3] {
					continue // it came up, and then no more
				}
				if s.Yolo && rnd.IntN(2) == 0 {
					s.Script(dir, l)
				} else {
					s.RunIn(dir, l, pick(rnd, []string{reviewtest.Yes, reviewtest.Yes, reviewtest.No, reviewtest.Nobody, reviewtest.FromNow}))
				}
				all = append(all, ran{l, dir, w.Now})
			}
			s.End()
		}
		w.Now = w.Now.Add(time.Duration(rnd.IntN(10)) * 24 * time.Hour)
		for _, k := range review(t, w).Sheet().Take {
			var words []string
			for _, these := range k.Pattern {
				words = append(words, "(?:"+strings.Join(mapped(these, regexp.QuoteMeta), "|")+")")
			}
			like := regexp.MustCompile(`(?:^|[\s(;'"])` + strings.Join(words, `\s+`) + `(?:$|[\s);'"])`)
			for _, r := range all {
				if !like.MatchString(r.text) {
					continue
				}
				switch n["came up"]++; {
				case k.Why == rulereview.Quiet && (r.at.After(k.Since) || k.Scope == rulereview.User) && r.at.After(k.Up):
					t.Errorf("seed %d: %v came up on %v: %q; the sheet says last on %v", seed, k.Rule, r.at, r.text, k.Up)
				case k.Why == rulereview.Gone && isThere(filepath.Join(w.Root, "web", k.File)) && (r.dir == "web" || strings.Contains(r.text, "cd ")):
					t.Errorf("seed %d: %v is said to be gone, and %q ran in %q", seed, k.Rule, r.text, r.dir)
				}
			}
			n[names[k.Why]]++
		}
	})
	for what, least := range map[string]int{"quiet": 100, "gone": 60, "came up": 200} {
		if n[what] < least {
			t.Errorf("%s: only %d", what, n[what])
		}
	}
}

func isThere(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func mapped(all []string, by func(string) string) []string {
	all = slices.Clone(all)
	for i := range all {
		all[i] = by(all[i])
	}
	return all
}

// TestSheetWalk: a user works for some weeks. What the files say was decided is what was, whatever became of the
// sessions. Of what the sheet says to add nothing lets run what the user said no to, with any of the others or
// without them; and what it says of how many questions that is, it is. A rule that is wide, with the
// narrow ones in its place, has nothing asked about but what the sheet says. They look at it twice: on the way, and
// at the end.
func TestSheetWalk(t *testing.T) {
	users := 30
	if testing.Short() {
		users = 8
	}
	n := walks(t, users, func(t *testing.T, seed uint64, n map[string]int) {
		rnd := rand.New(rand.NewPCG(seed, 117))
		w := world(t)
		w.Write(filepath.Join(w.Root, "go.mod"), "module shop\n")
		w.Write(filepath.Join(w.Root, "web/Makefile"), "test:\n")
		w.Write(filepath.Join(w.Root, "tools/check.sh"), "true\n")
		w.Write(filepath.Join(w.Root, "manage.py"), "pass\n")
		usual := []string{line(rnd), line(rnd), line(rnd), line(rnd), pick(rnd, lines) + " && " + pick(rnd, lines)}
		own := func(n int) { // what the user writes themselves, of which one says a lot
			text := []string{"allow " + pick(rnd, []string{"npm", "make", "go", "git", "python3", "gh", "sh"})}
			for range n {
				text = append(text, pick(rnd, []string{"allow", "allow", "allow", "prompt", "forbidden"})+" "+pick(rnd, patterns))
			}
			w.Rules(text...)
		}
		own(0)
		look := func() {
			v := review(t, w)
			if got, want := sayAll(tally(v.Past)), sayAll(told(w)); got != want {
				t.Fatalf("seed %d: the files say\n%s\nand it was\n%s", seed, got, want)
			}
			sheet := v.Sheet()
			rule := func(words []string, scope rulereview.Scope) *rulereview.Rule {
				r := &rulereview.Rule{Rule: remember.Rule(words), Scope: scope}
				r.File, r.Line = "new.rules", 1
				return r
			}
			door := func(rules []*rulereview.Rule) (runs func(s reviewtest.Said) bool) { // it says the same of a line each time, and is asked once
				said := map[[3]string]bool{}
				return func(s reviewtest.Said) bool {
					k := [3]string{s.Cwd, s.Dir, s.Text}
					yes, ok := said[k]
					if !ok {
						yes = asked(w, rules, s.Cwd, s.Dir, s.Text).Need == approval.Free
						said[k] = yes
					}
					return yes
				}
			}
			with := slices.Clone(v.Rules)
			for _, a := range sheet.Add {
				with = append(with, rule(a.Words, rulereview.Saved))
			}
			was, all := door(v.Rules), door(with)
			for i, a := range sheet.Add { // what is asked about without it, and not with it: with the others there, and with none of them
				n["added"]++
				at := len(v.Rules) + i
				but, only := door(slices.Delete(slices.Clone(with), at, at+1)), door(append(slices.Clone(v.Rules), with[at]))
				fewer, alone := 0, 0
				for _, s := range w.Said {
					if s.By != approval.ByUser && s.By != approval.ByTimeout && s.By != approval.ByRule || s.By == approval.ByRule && !s.Decision.Allows() {
						continue // nobody was asked
					}
					if all(s) && !but(s) {
						fewer++
					}
					if !was(s) && only(s) {
						alone++
					}
				}
				if fewer != a.Fewer || alone != a.Alone {
					t.Errorf("seed %d: with %v %d questions are fewer, %d of them with it alone, and the sheet says %d and %d", seed, a.Words, fewer, alone, a.Fewer, a.Alone)
				}
				if alone < fewer {
					n["not alone"]++
				}
			}
			for range 3 {
				some := slices.Clone(v.Rules)
				for _, r := range with[len(v.Rules):] {
					if rnd.IntN(2) == 0 {
						some = append(some, r)
					}
				}
				for i, runs := range []func(reviewtest.Said) bool{door(some), all} {
					for _, s := range w.Said {
						if s.By == approval.ByUser && (s.Decision == approval.Denied || s.Decision == approval.Abort) {
							if n["said no to"]++; !was(s) && runs(s) {
								t.Fatalf("seed %d: the user said no to %q, and it runs with %v", seed, s.Text, [][]*rulereview.Rule{some, with}[i][len(v.Rules):])
							}
						}
					}
				}
			}
			for _, x := range sheet.Not {
				if x.No != nil {
					n["not to be added"]++
				}
			}

			for _, k := range sheet.Take {
				if k.Why != rulereview.Wide {
					continue
				}
				n["wide"]++
				then := slices.DeleteFunc(slices.Clone(v.Rules), func(r *rulereview.Rule) bool { return r == k.Rule })
				for _, i := range k.Instead {
					then = append(then, rule(i.Words, rulereview.User))
				}
				runs := door(then)
				for _, s := range w.Said {
					if s.By != approval.ByRule || !s.Decision.Allows() || !slices.Contains(s.Rules, k.String()) || !was(s) {
						continue
					}
					said := slices.ContainsFunc(k.Besides, func(b rulereview.Instead) bool { return strings.Contains(s.Text, b.Words[0]) })
					if n["ran by a wide one"]++; !runs(s) && !said {
						t.Errorf("seed %d: %q ran by %v, and is asked about now; the sheet says %+v", seed, s.Text, k.Rule, k)
					}
				}
			}
		}
		var open []*reviewtest.Session // those that are over, and may go on
		for nth := range 25 {
			w.Now = w.Now.Add(time.Duration(1+rnd.IntN(60)) * time.Hour)
			if rnd.IntN(12) == 0 {
				own(rnd.IntN(3))
			}
			var s *reviewtest.Session
			switch i := rnd.IntN(len(open) + 1); {
			case i == len(open) || rnd.IntN(2) == 0:
				s = w.Open(pick(rnd, []string{"", "", "web"}))
			case rnd.IntN(3) == 0:
				s = open[i].RollBack(1)
				open = slices.Delete(open, i, i+1)
				n["rolled back"]++
			case rnd.IntN(3) == 0:
				s = open[i].Resume()
				open = slices.Delete(open, i, i+1)
			default:
				s = open[i].Fork(rnd.IntN(2) == 0)
				n["forked"]++
			}
			s.Yolo = rnd.IntN(10) == 0
			for range 1 + rnd.IntN(2) {
				s.Turn()
				for range rnd.IntN(5) {
					l := pick(rnd, usual)
					if rnd.IntN(3) == 0 {
						l = line(rnd)
					}
					say := reviewtest.Yes
					switch rnd.IntN(14) {
					case 0:
						say = reviewtest.No
					case 1:
						say = reviewtest.ForSession
					case 2:
						say = reviewtest.Nobody
					case 3:
						say = reviewtest.Late
					case 4:
						if s.Offered(l) {
							say = reviewtest.FromNow
						}
					}
					s.RunIn(pick(rnd, []string{"", "", "", "web"}), l, say)
				}
			}
			s.End()
			switch rnd.IntN(12) {
			case 0:
				must(t, w.Store.Archive(s.ID))
				n["archived"]++
			case 1:
				w.Compress()
				open = append(open, s)
				n["compressed"]++
			default:
				open = append(open, s)
			}
			if nth == 15 || nth == 24 {
				look()
			}
		}
	})
	for what, least := range map[string]int{"rolled back": 1, "forked": 2, "archived": 1, "compressed": 1, "added": 1, "not alone": 1, "said no to": 4, "not to be added": 1, "wide": 1, "ran by a wide one": 1} {
		if n[what] < least*users/2 {
			t.Errorf("%s: only %d with %d users", what, n[what], users)
		}
	}
}
