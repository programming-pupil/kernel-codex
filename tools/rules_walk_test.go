package tools_test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 115: what the rules say of a line is compared with what a real shell runs of it. There
// are no programs for it to run but stand-ins, which write down what they got, and have the
// shell run on if they are one that runs another.

const standIn = "#!/bin/sh\nprintf '%s\\0' \"$PWD\" \"${0##*/}\" \"$@\" '\x01' >>\"$LOG\"\n"

var (
	walked = []string{"git push origin", "git push", "git add a", "git -C web push", "git status", "make test", "make test V=1", "make ship", "gh pr view 3", "gh pr merge 3", "cat notes.md", "cat a.txt",
		"tail -n 1", "tail -n 1 a.txt", "q", `git "push" x`, "g''it push", `\git push`, "$w push", "git $v", `git "$v" a`, "$u", "git --no-pager push", "make $v", "cat $f", "git pu*", "make {test,ship}",
		"git push origin --force", "git push -f origin", "git push origin main -f", "git --no-pager push origin --force", "git push origin -uf", "git --force push origin", "git push origin -- --force", "git push origin \"$o\"", "git push -- --force"}
	plain = []string{"§", "§", "§ >/dev/null 2>&1", "§ | tail -n 1", "§ && cat a.txt", "§; make test", "make test && §", "cat a.txt | §",
		"cd web && §", "cd / && §", "cd .. && §", "cd; §", "make test && cd / && §", "make test; cd - && §", "cd web; cd ../..; §", "pushd / >/dev/null && §", "make test | cd / && §"}
	wraps = []string{"§ >out", "q || §", "§ & q", "$(§)", "q `§`", "(§)", "{ §; }",
		"if q; then §; fi", "for x in 1; do §; done", "x=1 §", "q <<E\n$(§)\nE", "sh <<'E'\n§\nE", "f() { §; }; f", "q \"$(§)\"", "sh -c ¶", "eval ¶", "bash -ec ¶", "env §", "env A=1 §", "sudo -u me §",
		"timeout 5 §", "xargs §", "echo ¶ | sh", "sh <<< ¶", "trap ¶ EXIT", "q\n§", "§ # q",
		"time -p §", "\"$s\" -u me §", "\"$b\" -c ¶", "q ${e:-'}'}; §", "q \"$(case a in a) q;; esac; q)\"; §",
		"bash -euo pipefail -c ¶", "{ echo ¶; } | sh", "echo ¶ | (q; sh)", "(sh) <<< ¶", ". /dev/stdin <<< ¶", "sh < <(echo ¶)", "echo -n ¶ | sh", "q <<E\n\tE\n'\nE\n§", "q $((1<<2\n)); §", "q [$(§)]", "q {$(§),a}",
		"if [[ -n a ]] { § }", "if [[ -n a ]] §", "{ q } always { § }", "function g h { § }; g"}
	standIns = map[string]string{"env": "while :; do case $1 in *=*) shift;; *) break;; esac; done", "sudo": "shift 2", "timeout": "shift", "xargs": "exec </dev/null"} // what comes in is words to xargs, and nothing for the other to read
	ruleable = [][]string{{"git", "push"}, {"git", "add"}, {"git"}, {"make", "test"}, {"make"}, {"gh", "pr", "view"}, {"gh", "pr"}, {"cat", "notes.md"}, {"cat"}, {"q"}, {"tail"}, {"git", "push", "origin"}, {"git", "push", "--force"}, {"git", "push", "-f"}, {"cd"}, {"cd"}, {"pushd"}}
)

// TestRulesWalk: lines put into one another in many ways, and rules that say this or that of the
// programs in them. Whatever they are,
//
//   - if a line runs without a question, each program that ran is one that a rule allows, word
//     for word, and that no rule is stricter with, or only looks; it ran where the session works;
//     and behind one that a rule allows, none looked at a file;
//   - if a program ran that a rule forbids, the line was not one to run without a question, and
//     the rule is named; so if it is to be asked about. An option in such a rule counts
//     wherever the program gets it.
func TestRulesWalk(t *testing.T) {
	if testing.Short() {
		t.Skip("it starts many shells")
	}
	for _, kind := range []usershell.Kind{usershell.Bash, usershell.Zsh} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			seed := uint64(time.Now().UnixNano())
			rnd := rand.New(rand.NewPCG(seed, 115))
			turn := snapped(t, looker(t, kind, nil))
			if err := os.WriteFile(filepath.Join(turn.Cwd, "notes.md"), []byte("made up\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			home, err := filepath.EvalSymlinks(turn.Cwd)
			if err != nil {
				t.Fatal(err)
			}
			bin, shell := t.TempDir(), turn.Shell.User.Path
			put := func(name, text string) {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"git", "make", "gh", "cat", "tail", "q"} {
				put(name, standIn)
			}
			for name, drop := range standIns {
				put(name, "#!/bin/sh\n"+drop+"\nexec \"$@\"\n")
			}
			for _, name := range []string{"sh", "bash"} {
				put(name, "#!/bin/sh\nexec "+shell+" \"$@\"\n")
			}
			free, stopped := 0, 0
			for i := 0; i < 240 || (free < 5 || stopped < 3) && i < 2000; i++ {
				if i%10 == 0 {
					turn.Rules = someRules(t, rnd)
				}
				line, in := walked[rnd.IntN(len(walked))], [][]string{plain, plain, wraps}[rnd.IntN(3)]
				for range 1 + rnd.IntN(2) {
					quoted := "'" + strings.ReplaceAll(line, "'", `'\''`) + "'"
					line = strings.NewReplacer("§", line, "¶", quoted).Replace(in[rnd.IntN(len(in))])
				}
				r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": line}), turn)
				fail := func(format string, args ...any) {
					t.Errorf("seed %d, %d: %q is %v %s\nby %s\n%s", seed, i, line, r.Need, became(r), shownRules(turn.Rules), fmt.Sprintf(format, args...))
				}
				if r.Need == approval.Forbidden && len(r.Rules) > 0 || r.Need == approval.Must && len(r.Rules) > 0 && i%4 > 0 {
					continue // most of those need no proof that they are stopped, and a shell takes its time
				}
				ruled := false
				for _, ran := range ranIn(t, shell, line, turn.Cwd, bin) {
					args := ran.args
					says, allowed := exactly(turn.Rules, args)
					if says != "" && says != execpolicy.Allow {
						if stopped++; r.Need == approval.Free || !slices.ContainsFunc(r.Rules, func(h execpolicy.Hit) bool { return execpolicy.Strictest(h.Decision, says) == h.Decision }) {
							fail("it ran %q, of which a rule says %s", args, says)
						}
					}
					if r.Need != approval.Free {
						continue
					}
					free++
					if ran.dir != home && !strings.HasPrefix(ran.dir, home+"/") {
						fail("without a question it ran %q in %s", args, ran.dir)
					}
					looks := args[0] == "cat" || args[0] == "tail" || slices.Equal(args, []string{"git", "status"})
					if !allowed && !looks {
						fail("without a question it ran %q, of which no rule says anything", args)
					}
					if !allowed && ruled && !strings.Contains(line, "|") && (args[0] == "cat" || len(args) > 3) { // the programs of a pipe write in any order
						fail("behind what a rule allows it ran %q", args)
					}
					ruled = ruled || allowed && !looks
				}
			}
			t.Logf("seed %d: %d programs ran without a question, %d that a rule stops", seed, free, stopped)
			if free < 5 || stopped < 3 {
				t.Errorf("seed %d: only %d ran without a question, and %d that a rule stops", seed, free, stopped)
			}
		})
	}
}

func someRules(t *testing.T, rnd *rand.Rand) *execpolicy.Policy {
	p := &execpolicy.Policy{}
	for _, words := range ruleable {
		if d := []execpolicy.Decision{"", "", execpolicy.Allow, execpolicy.Allow, execpolicy.Prompt, execpolicy.Forbidden}[rnd.IntN(6)]; d != "" {
			p.Add(rulesOf(t, fmt.Sprintf("prefix_rule([\"%s\"], \"%s\")", strings.Join(words, `", "`), d)))
		}
	}
	return p
}

// exactly is the strictest thing that the rules say of the command args, and whether one allows
// it, word for word. It is written here once more, as plainly as can be.
func exactly(p *execpolicy.Policy, args []string) (says execpolicy.Decision, allowed bool) {
	for _, r := range p.Rules {
		words := make([]string, len(r.Pattern))
		for i, w := range r.Pattern {
			words[i] = w[0]
		}
		if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			says = execpolicy.Strictest(says, r.Decision)
			allowed = allowed || r.Decision == execpolicy.Allow
		}
		if last := len(words) - 1; strings.HasPrefix(words[last], "-") && r.Decision != execpolicy.Allow {
			options := args[min(len(args), 1):]
			if i := slices.Index(options, "--"); i >= 0 {
				options = options[:i]
			}
			if words[0] == args[0] && slices.Contains(options, words[1]) && slices.ContainsFunc(options, func(o string) bool { return o == words[last] || words[last] == "-f" && o == "-uf" }) {
				says = execpolicy.Strictest(says, r.Decision)
			}
		}
	}
	return says, allowed && says == execpolicy.Allow
}

func shownRules(p *execpolicy.Policy) string {
	var all []string
	for _, r := range p.Rules {
		all = append(all, string(r.Decision)+" "+r.String())
	}
	return strings.Join(all, "; ")
}

// ran is a program that ran, and where.
type ran struct {
	dir  string
	args []string
}

// ranIn has the shell run line in dir, with the programs in bin, and no others, and returns
// which of them ran.
func ranIn(t *testing.T, shell, line, dir, bin string) (all []ran) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "log")
	cmd := exec.Command(shell, "-c", line)
	cmd.Dir, cmd.Env = dir, []string{"PATH=" + bin, "LOG=" + log, "HOME=/", "OLDPWD=/", "w=git", "v=push", "u=q", "f=a.txt", "s=sudo", "b=sh", "o=--force"}
	_ = cmd.Run()
	b, err := os.ReadFile(log)
	if err != nil {
		return nil // nothing ran
	}
	for entry := range strings.SplitSeq(strings.TrimSuffix(string(b), "\x01\x00"), "\x01\x00") {
		words := strings.Split(strings.TrimSuffix(entry, "\x00"), "\x00")
		all = append(all, ran{words[0], words[1:]})
	}
	return all
}
