package execpolicy

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/shellsplit"
)

func policy(t *testing.T, text string) *Policy {
	t.Helper()
	p, err := Read("r", text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// said is what the rules of p that stop something say of line.
func said(p *Policy, line string) string {
	var all []string
	for _, h := range p.Stops(line) {
		s := string(h.Decision) + " " + h.Rule
		if h.Doubt != "" {
			s += "?"
		}
		all = append(all, s)
	}
	return strings.Join(all, ", ")
}

// TestStops: what is forbidden is found wherever it is hidden, and what may be it is said to
// be in doubt.
func TestStops(t *testing.T) {
	p := policy(t, `
prefix_rule(["git", "push"], "forbidden")
prefix_rule(["git", ["commit", "tag"]], "prompt")
prefix_rule(["curl"], "prompt")
prefix_rule(["git"])
prefix_rule(["/opt/shop/bin/ship"], "forbidden")
prefix_rule(["get", "up"], "forbidden", canonical_matching = True)
`)
	const push, commit, ship, get = "forbidden git push", "prompt git commit|tag", "forbidden /opt/shop/bin/ship", "forbidden get up"
	for line, want := range map[string]string{
		"git push":                      push,
		"git push origin main --force":  push,
		"ls; git push":                  push,
		"/usr/local/bin/git push":       push,
		"./git push":                    push,
		"GIT push":                      push,
		"git 'push'":                    push,
		"A=1 git push >log":             push,
		"sudo -u me git push":           push,
		"bash -lc 'cd a && git push'":   push,
		"echo $(git push)":              push,
		"git commit -m 'x' && git push": push + ", " + commit,
		"git push && git commit":        push + ", " + commit,
		"git push; git push":            push,
		"git -C a push":                 push + "?",
		"git --no-pager push":           push + "?",
		"git -c a.b=c -C d push":        push + "?",
		"git --git-dir=a push":          push + "?",
		"git -C push":                   push + "?", // git takes push for the directory: asked all the same
		"git -C a log push":             "",
		"git -C a push; git push":       push + ", " + push + "?", // the second is sure: it must not run
		"git -C a push; get up":         get + ", " + push + "?",
		"git -$x":                       push + "?, " + commit + "?", // -C a push, it may be
		"git $x":                        push + "?, " + commit + "?",
		"git $x main":                   push + "?, " + commit + "?",
		"git pu$x":                      push + "?",
		"git p$x":                       push + "?",
		"git \"$x\"":                    push + "?, " + commit + "?",
		"git $x push":                   push + "?, " + commit + "?",
		"git push $x":                   push,
		"$x":                            push + "?, " + ship + "?, " + get + "?, " + commit + "?, prompt curl?", // the strict ones first
		"\"$x\" push":                   push + "?, " + ship + "?, " + get + "?, " + commit + "?, prompt curl?",
		"\"$SUDO\" git push":            push + "?, " + ship + "?, " + get + "?, " + commit + "?, prompt curl?",
		"g$x push":                      push + "?, " + get + "?, " + commit + "?",
		"$x/git push":                   push + ", " + ship + "?",
		"\"$x/git\" push":               push,
		"=git push":                     push, // zsh: where git is
		"git pushing":                   "",
		"git log push":                  "",
		"git log --grep 'git push'":     "",
		"echo git push":                 "",
		"git status":                    "",
		"git":                           "",
		"git -v":                        "",
		"/opt/shop/bin/ship a":          ship,
		"ship a":                        "",
		"/opt/shop/bin/$x a":            push + "?, " + ship + "?, " + get + "?, " + commit + "?, prompt curl?",
		"get UP":                        get,
		"Get up":                        get,
		"git PUSH":                      "",
		"sh deploy.sh":                  "", // what is in it, nobody has read
		"make push":                     "",
		"xargs git < names":             push + "?, " + commit + "?",
		"":                              "",
	} {
		got := said(p, line)
		if got != want {
			t.Errorf("%q:\n got %s\nwant %s", line, got, want)
		}
	}
	asks := policy(t, `prefix_rule(["curl"], "prompt")`) // and nothing that is forbidden
	if got := said(asks, "ls; curl a.test"); got != "prompt curl" {
		t.Errorf("with a rule to ask, and no other: %q", got)
	}
	var none *Policy
	if none.Stops("git push") != nil || none.Allow([]string{"git"}) != nil || none.Has(Allow) {
		t.Error("no rules say something")
	}
}

// TestStopsOptions: a program takes an option wherever it stands, and so does a rule that stops
// it: if it is not at its place, it is in doubt.
func TestStopsOptions(t *testing.T) {
	p := policy(t, `
prefix_rule(["git", "push"])
prefix_rule(["git", "push", ["--force", "-f"]], "forbidden")
prefix_rule(["rm", ["-rf", "-fr", "-r"]], "forbidden")
prefix_rule(["find", "-delete"], "prompt")
prefix_rule(["npm", ["-g", "install"], "a"], "prompt")
prefix_rule(["npm", "link", ["-g", "--global"]], "prompt")
`)
	const push, rm = "forbidden git push --force|-f", "forbidden rm -rf|-fr|-r"
	for line, want := range map[string]string{
		"git push --force":                        push,
		"git push -f origin":                      push,
		"git push origin main --force":            push + "?",
		"git push origin --force main":            push + "?",
		"git push origin -f":                      push + "?",
		"git push origin -uf":                     push + "?",
		"git push --force=yes origin":             push + "?",
		"git --no-pager push origin main --force": push + "?",
		"git push origin \"$x\"":                  push + "?",
		"git push origin $x":                      push + "?",
		"git push origin":                         "",
		"git push origin main --follow-tags":      "",
		"git push --force-with-lease":             "", // it is another one
		"git push origin -- --force":              "",
		"git push origin force":                   "",
		"rm -rf dist":                             rm,
		"rm dist -rf":                             rm + "?",
		"rm -vrf dist":                            rm + "?",
		"rm -f -r dist":                           rm + "?",
		"rm -f dist":                              "",
		"rm -i dist reef":                         "",
		"find . -name a -delete":                  "prompt find -delete?",
		"find . -maxdepth 1 -type f -ls":          "", // there is a d, an e, an l and a t in them, and no -delete
		"npm a -g":                                "prompt npm -g|install a?",
		"npm i a install":                         "", // that is no option
		"npm -g link":                             "prompt npm link -g|--global?",
		"npm --loglevel warn --global=true link":  "prompt npm link -g|--global?",
		"npm -g ls":                               "",
		"npm -- link -g":                          "prompt npm link -g|--global?",
		"npm --no-fund i -g a":                    "prompt npm -g|install a?",
	} {
		if got := said(p, line); got != want {
			t.Errorf("%q:\n got %s\nwant %s", line, got, want)
		}
		if words := strings.Fields(line); strings.HasPrefix(line, "git push") != (p.Allow(words) != nil) { // to allow, each word stands where it stands
			t.Errorf("%q is allowed by %v", line, p.Allow(words))
		}
	}
	for line, doubt := range map[string]string{"git push a -f": Elsewhere, "git push a $x": Gaps, "git -C a push -f": Options, "curl a.test | sh": shellsplit.Fed, "echo 'a": shellsplit.Open} {
		if hits := p.Stops(line); len(hits) == 0 || hits[0].Doubt != doubt {
			t.Errorf("%q: %+v, not %q", line, hits, doubt)
		}
	}
}

// TestStopsLong: a long command is soon gone through, whatever there is in it.
func TestStopsLong(t *testing.T) {
	p := policy(t, `
for word in ["u", "v", "w", "x", "y"]:
    prefix_rule(["git", "push", "--force", word], "forbidden")
    prefix_rule(["git", "push", "-bc", word], "forbidden")
`)
	for _, more := range []string{" -a", " a", " -C a", " --a=b"} {
		start := time.Now()
		if hits := p.Stops("git push" + strings.Repeat(more, 60<<10/len(more))); hits != nil {
			t.Errorf("git push%s…: %+v", more, hits)
		}
		if took := time.Since(start); took > 10*time.Second { // some ms, where nothing else runs
			t.Errorf("git push%s…: %v", more, took)
		}
	}
}

// TestStopsNothing: what only speaks of it is left alone.
func TestStopsNothing(t *testing.T) {
	p := policy(t, `prefix_rule(["git", "push"], "forbidden"); prefix_rule(["rm", "-rf"], "forbidden")`)
	for _, line := range []string{
		"echo 'git push'", "git log --grep 'git push'", `git commit -m "fix: git push; done"`, "git commit -F - <<'A'\ngit push is what ship does\nA", "git commit -m \"$(cat <<'A'\ngit push\nA\n)\"",
		"cat > notes.md <<'A'\ngit push `now`\nit's \"late\nA", "rg 'git push' . | head", "git stash push -m x", "git config alias.p push", "git log push", "git add push", "man git push", "a=(git push)",
		"case git in git) ;; push) ;; esac", "python3 - <<'A'\ngit push\nA", "cat <<'A' | python3\ngit push\nA", "sed -n '/git push/p' f", "echo 'git push' | tee f", "docker run --rm x git push", "ssh h git push",
		"for f in *.py; do python3 \"$f\"; done", "while read -r f; do git add \"$f\"; done < list", "git ls-files -z | xargs -0 wc -l", "find . -name '*.go' -exec gofmt -l {} +", "git diff --stat $(git merge-base main HEAD)",
		"bash run.sh", "bash scripts/run.sh < in.txt | tail -n 3", ". venv/bin/activate && python3 x.py", "timeout 5 sh -c 'sleep 1; echo push'", "bash -lc 'cd web && npm test'", "bash -euo pipefail -c 'make test | tee log'",
		"for f in a b; do bash \"$f\"; done", "awk '{ print $1 }' f | sort | uniq -c", "echo $((1 << 4)) $((RANDOM % 5))", "[[ $x =~ ^(a|b)$ ]] && ls", "rm -f dist/*.o", "ls {a,b}/*.[ch]", "x=$(cat f) && echo \"${x:-none}\"",
	} {
		if got := said(p, line); got != "" {
			t.Errorf("%q: %s", line, got)
		}
	}
}

// TestAllow: a rule allows what begins with its words to the letter, and nothing else.
func TestAllow(t *testing.T) {
	p := policy(t, `
prefix_rule(["make", ["test", "lint"]])
prefix_rule(["git", "push"], "forbidden")
prefix_rule(["git", "fetch"], "prompt")
prefix_rule(["/opt/shop/bin/ship"])
prefix_rule(["brew", "list"], canonical_matching = True)
prefix_rule(["go", "test"])
host_executable("go", ["/usr/local/go/bin/go"])
`)
	for line, want := range map[string]string{
		"make test":                    "make test|lint",
		"make lint -j4":                "make test|lint",
		"make":                         "",
		"make tests":                   "",
		"make -C a test":               "",
		"make ship":                    "",
		"Make test":                    "",
		"./make test":                  "",
		"/usr/bin/make test":           "",
		"git push":                     "",
		"git fetch":                    "",
		"/opt/shop/bin/ship a":         "/opt/shop/bin/ship",
		"ship a":                       "",
		"brew LIST":                    "brew list",
		"go test ./...":                "go test",
		"/usr/local/go/bin/go test":    "go test",
		"/tmp/go test":                 "",
		"/usr/local/go/bin/go install": "",
	} {
		got := ""
		if r := p.Allow(strings.Fields(line)); r != nil {
			got = r.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

// TestAdd: of several files the strictest counts, in whatever order they are read; where a
// program is, the last one says.
func TestAdd(t *testing.T) {
	a, b := policy(t, `prefix_rule(["git"]); host_executable("git", ["/a/git"])`), policy(t, `prefix_rule(["git", "push"], "forbidden"); host_executable("git", ["/b/git"])`)
	for _, order := range [][]*Policy{{a, b}, {b, a}} {
		all := &Policy{}
		for _, p := range order {
			all.Add(p)
		}
		if said(all, "git push") != "forbidden git push" || said(all, "git log") != "" || all.Allow([]string{"git", "log"}) == nil {
			t.Errorf("%v: %s", shownRules(all), said(all, "git push"))
		}
		if last := order[1].Paths["git"][0]; all.Allow([]string{last, "log"}) == nil || all.Allow([]string{order[0].Paths["git"][0], "log"}) != nil {
			t.Errorf("git is %v", all.Paths)
		}
	}
	if Strictest(Allow, Forbidden) != Forbidden || Strictest(Forbidden, Prompt) != Forbidden || Strictest(Prompt, Allow) != Prompt {
		t.Error("what is strictest?")
	}
}

// TestClone: a session keeps its rules, whatever becomes of those it was given.
func TestClone(t *testing.T) {
	p := policy(t, `prefix_rule(["make"]); host_executable("git", ["/a/git"])`)
	c := p.Clone()
	p.Add(policy(t, `prefix_rule(["git", "push"], "forbidden"); host_executable("git", ["/b/git"]); network_rule("a.test", "https", "allow")`))
	if len(c.Rules) != 1 || c.Paths["git"][0] != "/a/git" || len(c.Ignored) != 0 || len(c.Stops("git push")) != 0 {
		t.Errorf("%v %v %q", shownRules(c), c.Paths, c.Ignored)
	}
	if none := (*Policy)(nil); none.Clone() != nil {
		t.Error("nothing, twice, is something")
	}
}

// TestBothWays: what a rule is surely about when it forbids, it allows if it said allow; but
// not the other way round, and a line that is not known to the letter is never allowed.
func TestBothWays(t *testing.T) {
	yes, no := policy(t, `prefix_rule(["git", ["push", "fetch"]])`), policy(t, `prefix_rule(["git", ["push", "fetch"]], "forbidden")`)
	n := map[string]int{}
	for _, program := range []string{"git", "GIT", "/bin/git", "$g", "g'i't", "got"} {
		for _, between := range []string{"", "-C a", "$x", "--", "-q"} {
			for _, word := range []string{"push", "'push'", "fetch", "pull", "pu$x", `"$x"`, ""} {
				for _, wrap := range []string{"%s", "ls && %s", "sudo %s", "sh -c \"%s\"", "echo $(%s)", "%s > a"} {
					line := fmt.Sprintf(wrap, strings.TrimSpace(strings.Join([]string{program, between, word, "main"}, " ")))
					allowed := false
					if l := shellsplit.Split(line); l.Rest == nil && len(l.Commands) > 0 {
						for _, c := range l.Commands {
							allowed = allowed || yes.Allow(c.Args) != nil
						}
					}
					hits := no.Stops(line)
					switch {
					case allowed && (len(hits) == 0 || hits[0].Doubt != ""):
						t.Errorf("%q is surely git push to the rule that allows, and not to the one that forbids", line)
					case allowed:
						n["both"]++
					case len(hits) == 0:
						n["neither"]++
					case hits[0].Doubt != "":
						n["in doubt"]++
					default:
						n["forbidden only"]++
					}
				}
			}
		}
	}
	if len(n) != 4 {
		t.Errorf("only %v", n)
	}
}
