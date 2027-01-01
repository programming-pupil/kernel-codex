package tools_test

import (
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 116: what a yes from now on would keep, and when it is not to be had.

// keeper is a turn that has a place to keep rules, with those of text.
func keeper(t *testing.T, text string) tools.Turn {
	t.Helper()
	turn := snapped(t, looker(t, usershell.Bash, nil))
	turn.Rules, turn.Keeps = rulesOf(t, text), remember.Known
	return turn
}

// kept is what a yes from now on to r would keep, as it would be told.
func kept(r approval.Request) string {
	var all []string
	for _, k := range r.Keep {
		all = append(all, strings.Join(k.Words, " "))
	}
	if r.NoKeep != "" {
		all = append(all, "no: "+r.NoKeep)
	}
	return strings.Join(all, "; ")
}

// yes is turn once the user said yes from now on to r.
func yes(turn tools.Turn, r approval.Request) tools.Turn {
	all := &execpolicy.Policy{}
	if turn.Kept != nil {
		all.Add(turn.Kept())
	}
	for _, k := range r.Keep {
		all.Rules = append(all.Rules, remember.Rule(k.Words))
	}
	turn.Kept = func() *execpolicy.Policy { return all }
	return turn
}

func TestKeep(t *testing.T) {
	turn := keeper(t, `
prefix_rule(["make", "lint"])
prefix_rule(["git", "push"], "forbidden")
prefix_rule(["curl"], "prompt")
`)
	away := t.TempDir()
	outside, gits := " is outside of where you work", " is in .git, and what is there git goes by"
	for _, c := range []struct {
		line, want string
		args       map[string]any
	}{
		{"make test", "make test", nil},
		{"make test 2>&1 | tail -n 5", "make test", nil},
		{"cat a.txt && make test", "make test", nil},
		{"git add a.txt && git commit -m 'free shipping from 88'", "git add; git commit", nil},
		{"make test && make test", "make test", nil},
		{"make lint && make test", "make test", nil}, // the other has a rule
		{"make lint && cat a.txt && make test", "no: cat a.txt would be asked about all the same: what comes before it may put another file there", nil},
		{"cd web && make test", "make test", nil},
		{"cd web && touch ../b.txt", "no: ../b.txt" + outside, nil}, // if there is no web, the line goes on here
		{"make test", "make test", map[string]any{"workdir": "web"}},
		{"touch b.txt", "touch", nil},
		{"make ship", "make ship", nil}, // what the Makefile does for it, nobody here knows

		{"rm a.txt", "no: rm is not on the list of what one can say yes to for good", nil},
		{"make test && rm a.txt", "no: rm is not on the list of what one can say yes to for good", nil},
		{"python3 -c 'print(1)'", "no: python3 -c is not on the list of what one can say yes to for good", nil},
		{"make test > out.txt", "no: not all of it is understood: > writes to a file", nil},
		{"for f in *; do touch $f; done", "no: not all of it is understood: for is the shell's own language, not a command", nil},
		{"make test && cat a.txt", "no: cat a.txt would be asked about all the same: what comes before it may put another file there", nil},
		{"make test", "no: it runs outside of where you work", map[string]any{"workdir": away}},
		{"make test", "no: it is for sh, and not for your shell", map[string]any{"shell": "sh"}},
		{"touch " + away + "/a.txt", "no: " + away + "/a.txt" + outside, nil},
		{"touch ../a.txt", "no: ../a.txt" + outside, nil},
		{"make -C" + away + " test", "no: -C" + away + outside, nil},
		{"go build -o=/etc/x .", "no: -o=/etc/x" + outside, nil},
		{"git add '~/notes'", "no: ~/notes" + outside, nil},
		{"touch .git/hooks/pre-commit", "no: .git/hooks/pre-commit" + gits, nil},
		{"touch .GIT/config", "no: .GIT/config" + gits, nil},
		{"mkdir -p web/../.git/hooks", "no: web/../.git/hooks" + gits, nil},
		{"go build -o .git/hooks/pre-commit .", "no: .git/hooks/pre-commit" + gits, nil},
		{"go build -o=.git/hooks/pre-commit .", "no: -o=.git/hooks/pre-commit" + gits, nil},
		{"make -C.git test", "no: -C.git" + gits, nil},
		{"touch pre-commit", "no: it runs in .git, and what is there git goes by", map[string]any{"workdir": ".git/hooks"}},
		{"touch .gitignore .github/a.yml", "touch", nil},
		{"git commit -m 'see https://shop.test/a and .git/hooks'", "git commit", nil},
		{"go test ./... && git diff", "no: git diff would be asked about all the same: what comes before it may put another file there", nil},
		{"make a; make b; make c; make d; make e; make f", "no: it would be 6 rules at once", nil},

		// Asked about each time, by a rule: that it is, is said with the rule.
		{"curl https://shop.test", "", nil},
		{"make test && curl https://shop.test", "", nil},
		// Nothing to ask.
		{"cat a.txt", "", nil},
		{"make lint", "", nil},
		{"git push", "", nil},
	} {
		args := map[string]any{"cmd": c.line}
		for k, v := range c.args {
			args[k] = v
		}
		r := needOf(t, tools.ExecCommand(), input(t, args), inRepo(t, turn))
		if got := kept(r); got != c.want {
			t.Errorf("%q %v:\n got %s\nwant %s", c.line, c.args, got, c.want)
			continue
		}
		if len(r.Keep) == 0 {
			continue
		}
		if now := needOf(t, tools.ExecCommand(), input(t, args), inRepo(t, yes(turn, r))); now.Need != approval.Free || len(now.Rules) == 0 {
			t.Errorf("%q: said yes to from now on, and asked about: %s", c.line, became(now))
		}
	}
	for line, want := range map[string]string{"make test": "make test -k", " make test -k ": "", "make test -j4": "make test -k"} { // what they have before them already is no example
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
		if len(r.Keep) != 1 || r.Keep[0].As != want || r.Keep[0].Not != "make test deploy" {
			t.Errorf("%q: %+v, want %q", line, r.Keep, want)
		}
	}
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test && rm a.txt"}), yes(keeper(t, ""), needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test"}), turn))); !r.Ruled {
		t.Errorf("what they said yes to is no rule, for the model: %+v", r)
	}
	stops := keeper(t, `prefix_rule(["make", "test", "-k"], "prompt")`)
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test"}), stops); len(r.Keep) != 1 || r.Keep[0].As != "" {
		t.Errorf("a rule still asks about make test -k, and: %+v", r.Keep)
	}
	if err := os.MkdirAll(filepath.Join(turn.Cwd, ".git", "worktrees", "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "cd .git/worktrees && touch x"}), turn); kept(r) != "no: it runs in .git, and what is there git goes by" {
		t.Errorf("behind a cd: %s", kept(r))
	}
	// A project that lies in a folder of that name, as git has worktrees in one, is one like any other.
	turn.Cwd = filepath.Join(turn.Cwd, ".git", "worktrees", "shop")
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "touch b.txt"}), turn); kept(r) != "touch" {
		t.Errorf("below a .git: %s", kept(r))
	}
	turn.Keeps = nil
	if r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test"}), turn); kept(r) != "" {
		t.Errorf("there is no place to keep it, and: %s", kept(r))
	}
}

// TestKeptIsForHere: what the user said yes to from now on, they said of this project. A rule they
// wrote is about every place the words name.
func TestKeptIsForHere(t *testing.T) {
	away := t.TempDir()
	for line, want := range map[string]string{
		"touch b.txt": "runs", "touch web/b.txt": "runs", "touch ./b..txt": "runs", "touch web/../b.txt": "runs", "touch HEAD~1": "runs",
		"touch " + away + "/b.txt": "asked", "touch ../b.txt": "asked", "touch web/../../b.txt": "asked", "touch '~/b.txt'": "asked",
		"touch -r/etc/hosts b.txt": "asked", "touch --reference=/etc/hosts b.txt": "asked", "touch b.txt -- /b.txt": "asked",
		"touch .git/hooks/pre-commit": "asked", "touch .gitignore": "runs", "touch .github/a.yml": "runs",
		"cd .git/hooks && touch pre-commit": "asked",
		"cd web && touch ../b.txt":          "runs", "cd web && touch ../../b.txt": "asked",
	} {
		for _, who := range []string{"said yes", "wrote"} {
			turn := keeper(t, "")
			if err := os.MkdirAll(filepath.Join(turn.Cwd, ".git", "hooks"), 0o755); err != nil {
				t.Fatal(err)
			}
			p := rulesOf(t, `prefix_rule(["touch"])`)
			if who == "wrote" {
				turn.Rules, want = p, "runs"
			} else {
				turn.Kept = func() *execpolicy.Policy { return p }
			}
			got, _, _ := strings.Cut(became(needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)), ",")
			if line == "cd web && touch ../b.txt" && who == "said yes" {
				want = "asked" // both count, where the cd leads and where it began: if there is no web, the line goes on there
			}
			if got != want {
				t.Errorf("%s: %s: %s, want %s", who, line, got, want)
			}
		}
	}
}

// TestKeepByALink: a project may be worked in by another path than the disk has for it: /tmp on a
// Mac is a link. What is in it is in it all the same, if it is there or not, and what is not is
// not. Lesson 116.
func TestKeepByALink(t *testing.T) {
	turn := keeper(t, "")
	link := filepath.Join(t.TempDir(), "shop")
	if err := os.Symlink(turn.Cwd, link); err != nil {
		t.Fatal(err)
	}
	away := t.TempDir()
	if err := os.Symlink(away, filepath.Join(turn.Cwd, "web", "out")); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"new": filepath.Join(away, "none"), "there": "../there", "round": "round"} { // none of it is there
		if err := os.Symlink(to, filepath.Join(turn.Cwd, "web", name)); err != nil {
			t.Fatal(err)
		}
	}
	inside := turn.Cwd
	for _, cwd := range []string{inside, link} {
		turn.Cwd = cwd
		for line, want := range map[string]string{
			"go test ./...":                   "go test",
			"touch " + link + "/new/b.txt":    "touch",
			"touch " + inside + "/new/b.txt":  "touch",
			"touch ../new.txt":                "no: ../new.txt is outside of where you work",
			"touch " + away + "/new.txt":      "no: " + away + "/new.txt is outside of where you work",
			"touch " + cwd + "/web/out/b.txt": "no: " + cwd + "/web/out/b.txt is outside of where you work",
			"touch " + cwd + "/web/new":       "no: " + cwd + "/web/new is outside of where you work",
			"touch " + cwd + "/web/there":     "touch",
		} {
			if got := kept(needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)); got != want {
				t.Errorf("in %s, %s: %q, want %q", cwd, line, got, want)
			}
		}
	}
	needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "touch " + inside + "/web/round"}), turn) // comes to an end
}

// TestKeepWithoutAList: without readonly, each command of a line needs a rule.
func TestKeepWithoutAList(t *testing.T) {
	turn := keeper(t, `prefix_rule(["make", "lint"])`)
	turn.Looks = nil
	for line, want := range map[string]string{
		"make test":              "make test",
		"make lint && make test": "make test",
		"cat a.txt && make test": "no: cat is not on the list of what one can say yes to for good",
	} {
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
		if got := kept(r); got != want {
			t.Errorf("%q: %s, want %s", line, got, want)
		}
	}
}

// TestOffersAreTrue goes at random through lines, rules of the user's, and what they said yes to
// before: a yes from now on lets the line run; the example that is to run does, and the other is
// asked about still; and what it was not said of is as it was before.
func TestOffersAreTrue(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	// Each command, and what it does. A yes from now on to the one is a yes to another that does
	// the same; "": it is asked about each time, or there is nothing to ask.
	does := map[string]string{
		"make test": "make test", "make test -k -j4": "make test", "make ship": "make ship", "make test ship": "make test ship", "make -C web lint": "make -C web lint",
		"make test 'PY=sh -c x;'": "", "make test --eval='a: ; true'": "", "echo a | make -f - test": "", "make ship -n": "", "make test -C web": "make test -C web", "make test -f web/Makefile": "make test -f web/Makefile",
		"npm run dev": "npm run dev", "npm run dev --silent": "npm run dev", "npm run dev -- wipe": "npm run dev -- wipe", "npm run dev --prefix web": "npm run dev --prefix web", "npm run dev 'MODE=x'": "npm run dev MODE=x", "npm test": "npm test", "npm test -- --watch": "npm test -- --watch",
		"go test ./...": "go test", "go test -race ./web": "go test", "go test -exec ./x.sh ./...": "", "go test -C web ./...": "go test -C web", "go run . show": "go run . show", "go run . wipe": "go run . wipe",
		"python3 tools/db.py show": "db show", "python3 tools/db.py show data/a.db": "db show", "python3 tools/db.py drop": "db drop", "python3 tools/db.py": "db", "python3 tools/db.py data/a.db 12": "db", "python3 tools/db.py data/a.db --force": "db a.db --force", "python3 tools/db.py 'drop all of it'": "db drop all",
		"./check.sh": "check", "./check.sh api/total.py": "check", "./check.sh --fix": "check --fix", "./check.sh ../x": "", "sh check.sh": "sh check", "sh check.sh reset": "sh check reset",
		"mvn test": "mvn test", "mvn test -Dtest=CartTest": "mvn test", "mvn test deploy": "", "mvn test -Dexec.executable=sh": "", "pytest -q": "pytest", "pytest api --tb=short": "pytest", "pytest --basetemp=web": "", "gh pr view 12": "gh pr view", "gh pr view 12 --json title --jq '$ENV'": "",
		"git add a.txt": "git add", "git add -A": "git add", "git commit -m 'a b'": "git commit", "git commit --no-verify -m x": "", "git push": "", "touch b.txt": "touch", "touch /etc/b.txt": "", "rm b.txt": "", "docker compose up -d": "up", "docker compose up -V": "", "dotnet build": "dotnet build", "dotnet build /p:PreBuildEvent=x": "",
		"make test '' ship": "", "make test ' ' ship": "make test _ ship", "go test '' -exec ./x.sh": "", "python3 tools/db.py show '' drop": "", "gh pr view https://x.test/b/pull/1": "", "touch .git/hooks/pre-commit": "", "go build -o .git/hooks/a .": "", "go build -o bin/a .": "go build",
		"cat a.txt": "", "tail -n 1": "", "echo done": "", "cd web": "", "ls": "", "env": "",
	}
	commands := slices.Sorted(maps.Keys(does))
	rules := []string{`prefix_rule(["make", "lint"])`, `prefix_rule(["make", "test", "clean"], "prompt")`, `prefix_rule(["make", "deploy"])`, `prefix_rule(["git", "push"], "forbidden")`,
		`prefix_rule(["git"], "prompt")`, `prefix_rule(["npm", "run", "deploy"])`, `prefix_rule(["go", "install"])`, `prefix_rule(["touch", "a.txt"], "forbidden")`, `prefix_rule(["python3"])`}
	rnd := rand.New(rand.NewPCG(116, 1))
	offered, examples, withheld := 0, 0, 0
	base := keeper(t, "")
	for range 200 {
		var text []string
		for range rnd.IntN(3) {
			text = append(text, rules[rnd.IntN(len(rules))])
		}
		turn := base
		turn.Rules = rulesOf(t, strings.Join(text, "\n"))
		need := func(turn tools.Turn, line string) approval.Request {
			return needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
		}
		was := map[string]approval.Request{} // what each of these comes to, before the next yes
		for range 8 {
			other := commands[rnd.IntN(len(commands))]
			was[other] = need(turn, other)
		}
		for range 4 {
			parts := []string{commands[rnd.IntN(len(commands))]}
			line := parts[0]
			for range rnd.IntN(3) {
				parts = append(parts, commands[rnd.IntN(len(commands))])
				line += []string{" && ", "; ", " | ", " || "}[rnd.IntN(4)] + parts[len(parts)-1]
			}
			r := need(turn, line)
			if len(r.Keep) == 0 {
				withheld++
				if r.Need == approval.Must && !r.Once && r.NoKeep == "" {
					t.Errorf("%q: nobody says why there is no yes from now on", line)
				}
				continue
			}
			offered++
			after := yes(turn, r)
			if got := need(after, line); got.Need != approval.Free {
				t.Errorf("%s\n%q: said yes to from now on, and is %s", text, line, became(got))
			}
			for _, k := range r.Keep {
				if k.As != "" {
					examples++
					if got := need(after, k.As); got.Need != approval.Free {
						t.Errorf("%s\n%q: it says %q would run, and it is %s", text, line, k.As, became(got))
					}
				}
				if k.Not != "" {
					if got := need(after, k.Not); got.Need == approval.Free {
						t.Errorf("%s\n%q: it says %q would be asked about, and it is %s", text, line, k.Not, became(got))
					}
				}
			}
			for other, before := range was { // what it was not said of
				now := need(after, other)
				same := does[other] != "" && slices.ContainsFunc(parts, func(p string) bool { return does[p] == does[other] })
				if before.Need != now.Need && !same {
					t.Errorf("%q: %q was %s, and is %s", line, other, became(before), became(now))
				}
				was[other] = now
			}
			turn = after
		}
	}
	if offered < 250 || examples < 250 || withheld < 250 {
		t.Errorf("offered %d times, %d examples, not to be had %d times: it does not go where it should", offered, examples, withheld)
	}
}
