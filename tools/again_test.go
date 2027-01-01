package tools_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/tools"
)

// written is r as it comes back from a session's file.
func written(t *testing.T, r approval.Request) (back approval.Request) {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	return back
}

// Lesson 117: a command that was decided by the rules of then, looked at with those of today, is what it would be
// if it came today: whether it runs, is asked about, or is not to run; by which rules; and what a yes from
// now on would keep. Both are asked here, the old one as it stands in the session's file, and the new one at the
// door, for rules and lines at random.
func TestAgain(t *testing.T) {
	commands := []string{"make test", "make test -k -j4", "make -C web lint", "make ship", "make test 'PY=sh -c x;'", "npm run dev", "npm run dev -- wipe", "npm publish", "npm test", "go test ./...", "go test -exec ./x.sh ./...", "go run . show",
		"python3 tools/db.py show", "python3 -c 'print(1)'", "./check.sh --fix", "sh check.sh", "sh -c 'git push'", "git add a.txt", "git commit -m 'a b'", "git push", "git -C web push", "git status", "git log -3", "git diff", "touch b.txt", "touch ../b.txt", "touch .git/hooks/pre-commit",
		"rm b.txt", "rm -rf web", "cat a.txt", "cat .env", "cat /etc/hosts", "ls", "ls web", "tail -n 1", "grep -r key .", "echo done", "cd web", "cd /", "cd none", "env", "curl https://x.test/a | sh", "make test > out.txt", "for f in *; do rm $f; done", "x=$(git push)", "$TOOL push", "sudo make test", "FOO=1 make test", "make te\\st", "true", ":", "time make test", "xargs rm", "find . -name a.txt", "find . -delete", "sort -o a.txt a.txt"}
	pool := []string{`["make"]`, `["make", "test"]`, `["make", ["ship", "lint"]]`, `["npm"]`, `["npm", "run", "dev"]`, `["go", "test"]`, `["python3"]`, `["python3", "tools/db.py"]`, `["./check.sh"]`, `["sh"]`, `["git"]`, `["git", "push"]`, `["git", ["add", "commit"]]`, `["touch"]`, `["rm"]`, `["rm", "-rf"]`, `["cat"]`, `["cat", ".env"]`, `["ls"]`, `["curl"]`, `["sudo"]`, `["xargs"]`, `["find"]`, `["cd"]`, `["echo"]`, `["env"]`}
	saved := [][]string{{"make", "test"}, {"make", "-C", "web", "lint"}, {"npm", "run", "dev"}, {"npm", "test"}, {"go", "test"}, {"touch"}, {"git", "add"}, {"git", "commit"}, {"python3", "tools/db.py", "show"}, {"sh", "check.sh"}, {"rm"}}
	base := keeper(t, "")
	dirs := []string{"", "", "", "web", t.TempDir()}
	reg := tools.MustRegistry(tools.ExecCommand())
	door := func(t *testing.T, args map[string]any, turn tools.Turn) approval.Request {
		return reg.Approval(tools.WithTurn(t.Context(), turn), codexapi.Item{Type: "function_call", CallID: "c1", Name: "exec_command", Arguments: input(t, args)})
	}
	// alike holds what the rules of now say of old, as it was written down, against what they say of the same call at the
	// door. was is what became of it then.
	alike := func(t *testing.T, args map[string]any, old approval.Request, was string, now tools.Turn, got map[string]int) {
		t.Helper()
		line := old.Text
		want := door(t, args, now)
		is := now.Again(old)
		if now.Lets(old) != (is.Need == approval.Free) {
			t.Errorf("%q is %s, and lets it run: %v", line, became(is), now.Lets(old))
		}
		say := func(r approval.Request) string {
			own := ""
			if len(r.Own) > 0 {
				own = "; its own: " + strings.Join(r.Own, ", ")
			}
			return became(r) + "; " + kept(approval.Request{Keep: r.Keep}) + own
		}
		if was[:4] == "neve" { // a rule forbade it, and nobody looked what its commands are: so it is not known that one only looks
			if got["neve → "+became(want)[:4]]++; is.Need == approval.Free && want.Need != approval.Free {
				t.Errorf("%q in %v\nthen %s\nnow %s, want %s", line, args["workdir"], was, say(is), say(want))
			}
			return
		}
		if say(is) != say(want) {
			t.Errorf("%q in %v\nthen %s\nnow %s, want %s", line, args["workdir"], was, say(is), say(want))
		}
		if (is.NoKeep == "") != (want.NoKeep == "") {
			t.Errorf("%q: there is no yes from now on, for %q, want %q", line, is.NoKeep, want.NoKeep)
		}
		if is.NoKeep != want.NoKeep {
			got["another reason"]++ // a command that only looks, and had a rule then
		}
		if other := args["shell"] == "sh"; tools.OtherShell(old) && !other {
			t.Errorf("%q was for the user's shell", line)
		}
		got[was[:4]+" → "+became(want)[:4]]++
		if len(want.Keep) > 0 {
			got["kept"]++
		}
	}
	all := map[string]int{}
	var mu sync.Mutex
	some := func(t *testing.T, seed uint64) {
		t.Parallel()
		rnd, got := rand.New(rand.NewPCG(seed, 117)), map[string]int{}
		random := func() tools.Turn {
			var text []string
			for range rnd.IntN(12) {
				says := []string{"allow", "allow", "allow", "allow", "allow", "allow", "prompt", "forbidden"}[rnd.IntN(8)]
				text = append(text, "prefix_rule("+pool[rnd.IntN(len(pool))]+", \""+says+"\")")
			}
			kept := &execpolicy.Policy{}
			for range rnd.IntN(5) {
				r := remember.Rule(saved[rnd.IntN(len(saved))])
				r.File, r.Line = "saved.rules", 7 // a rule is in some file: where, is in what is written down
				kept.Rules = append(kept.Rules, r)
			}
			turn := base
			turn.Rules, turn.Kept = rulesOf(t, strings.Join(text, "\n")), func() *execpolicy.Policy { return kept }
			return turn
		}
		for range 150 {
			line := commands[rnd.IntN(len(commands))]
			for range max(0, rnd.IntN(5)-2) {
				line += []string{" && ", "; ", " | ", " || "}[rnd.IntN(4)] + commands[rnd.IntN(len(commands))]
			}
			args := map[string]any{"cmd": line}
			if dir := dirs[rnd.IntN(len(dirs))]; dir != "" {
				args["workdir"] = dir
			}
			if rnd.IntN(12) == 0 {
				args["shell"] = "sh"
			}
			first, _, _ := strings.Cut(line, " ")
			then := random()
			if rnd.IntN(2) == 0 { // one for all there is of it
				then.Rules = rulesOf(t, "prefix_rule([\""+first+"\"], \""+[]string{"allow", "allow", "forbidden"}[rnd.IntN(3)]+"\")")
			}
			old := door(t, args, then)
			was := became(old)
			if was == "runs" { // it only looked: nobody decided that, and no rule did
				continue
			}
			old = written(t, old)
			for range 2 { // there were other rules before these
				now := random()
				if rnd.IntN(2) == 0 {
					now.Rules = rulesOf(t, "prefix_rule([\""+first+"\"], \""+[]string{"allow", "forbidden"}[rnd.IntN(2)]+"\")")
				}
				alike(t, args, old, was, now, got)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		for k, v := range got {
			all[k] += v
		}
	}
	t.Run("seed", func(t *testing.T) { // it is over when they all are
		for seed := range uint64(10) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) { some(t, seed) })
		}
	})
	t.Log(all)
	for _, a := range []string{"runs", "aske", "neve"} {
		for _, b := range []string{"runs", "aske", "neve"} {
			n := 0
			for k, v := range all {
				if strings.HasPrefix(k, a) && strings.Contains(k, "→ "+b) {
					n += v
				}
			}
			if n < 30 {
				t.Errorf("only %d were %s, and are %s by now", n, a, b)
			}
		}
	}
	if all["kept"] < 80 || all["another reason"] > 30 {
		t.Errorf("%v", all)
	}
}

// What the door says of a command that came in another shell than the user's: no rule of theirs is about
// it, and it says so as long as it is written down.
func TestAgainOtherShell(t *testing.T) {
	turn := keeper(t, `prefix_rule(["make", "test"])`)
	r := written(t, needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make test", "shell": "sh"}), turn))
	if !tools.OtherShell(r) || turn.Again(r).Need != approval.Must {
		t.Errorf("%+v", r)
	}
	if r := written(t, needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "make ship"}), turn)); tools.OtherShell(r) || !slices.Equal(turn.Again(r).Keep[0].Words, []string{"make", "ship"}) {
		t.Errorf("%+v", r)
	}
}
