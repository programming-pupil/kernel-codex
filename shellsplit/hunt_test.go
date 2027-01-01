package shellsplit_test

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

	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// shown is a command as the tests write it: a … is what is not known, …+ what may be
// several words; behind a < is what starts it. ?fed, ?open and ?much are for what may be any.
func shown(f shellsplit.Found) string {
	var ws []string
	if f.Any != "" {
		return map[string]string{shellsplit.Fed: "?fed", shellsplit.Open: "?open", shellsplit.TooMuch: "?much"}[f.Any]
	}
	for _, w := range f.Words {
		s := strings.ReplaceAll(w.Text, shellsplit.Gap, "…")
		if w.Bare {
			s += "+"
		}
		if strings.ContainsAny(s, " \n") || s == "" {
			s = fmt.Sprintf("%q", s)
		}
		ws = append(ws, s)
	}
	s := strings.Join(ws, " ")
	if len(f.Behind) > 0 {
		s += " < " + strings.Join(f.Behind, " ")
	}
	return s
}

func allShown(all []shellsplit.Found) string {
	var s []string
	for _, f := range all {
		s = append(s, shown(f))
	}
	return strings.Join(s, " | ")
}

// TestHunt: where a command may hide.
func TestHunt(t *testing.T) {
	for line, want := range map[string]string{
		"git push":                           "git push",
		"ls; git push && ls":                 "ls | git push | ls",
		`'git' "push"`:                       "git push",
		`g\it pu''sh`:                        "git push",
		`$'\x67it' $'pu\163h' $'\u67'`:       "git push g",
		"git push 2>&1 >/dev/null":           "git push",
		"2>out git push >>a b":               "git push b",
		"git push &>log":                     "git push",
		"git push&":                          "git push",
		"ls ~ && git push":                   "ls … | git push",
		"$X push":                            "…+ push",
		`"$X" push`:                          "…+ push", // it may be sudo git
		"$=X push":                           "…+ push",
		`"$X:t" push; $=X:h $1a:`:            "…+ push | …+ …:+",
		`"$@" push`:                          "…+ push",
		`git "$@" "$x" "${a[@]}"`:            "git …+ … …+",
		`"${a[@]}" push`:                     "…+ push",
		"${X:-git} push":                     "…+ push",
		"git ${X}sh ..$y":                    "git …sh+ ..…+",
		"~/bin/git push":                     "…/bin/git push",
		"=git push":                          "=git push",
		"rm *.o [ab] {a,b} {}":               "rm ….o … …+ {}",
		"A=1 B='2 3' git push":               "git push",
		"echo $(git push)":                   "git push | echo …+",
		"echo `git push`":                    "git push | echo …+",
		"echo `echo \\`git push\\` \\a`; ls": `git push | echo …+ a | echo …+ | ls`,
		`"$(case $x in a) b;; (c) d;; esac; e)"; ls`:       "b | c | d | e | …+ | ls",
		"$(case a in a) case b in b) c;; esac;; esac); ls": "c | …+ | ls",
		`echo ${x:-'}'} ${x:-"}"} ${x:-\}} ${x:-${y}}; ls`: "echo …+ …+ …+ …+ | ls",
		`echo "${x:-'}" ${x:-$(git push)`:                  "git push | ?open | echo … …+",
		"$( (ls); git push)":                               "ls | git push | …+",
		`echo "a $(git push "$(ls)") b"`:                   `ls | git push … | echo "a … b"`,
		"echo ${x:-$(git push)}":                           "git push | echo …+",
		"cat <(git push)":                                  "git push | cat …",
		"(cd a; git push)":                                 "cd a | git push",
		"if [ -d a ]; then git push; fi":                   "[ -d a ] | git push",
		"[[ -d a ]] || git push":                           "[[ -d a ]] | git push",
		"for x in a b; do git push; done | wc":             "git push | wc",
		"while true\ndo\n git push\ndone":                  "true | git push",
		"! git push":                                       "git push",
		"{ git push; }":                                    "git push",
		"f() { git push; }; f":                             "f | git push | f",
		"function f { git push; }":                         "git push",
		"case $x in a) git push;; esac":                    "git push",
		"time git push":                                    "git push",
		"time -p git push":                                 "git push",
		"echo a # git push\ngit pull":                      "echo a | git pull",
		"echo 'git push'":                                  `echo "git push"`,
		`git commit -m "git push; git push"`:               `git commit -m "git push; git push"`,
		"git \\\n push":                                    "git push",
		"cat <<EOF\ngit push\nEOF\nls":                     "cat | ls",
		"cat <<-'E'\n\tgit push\n\tE\nls":                  "cat | ls",
		"cat <<'E'\n`git push` $(git push)\nE":             "cat",
		"cat <<\\E\n`git push`\nE":                         "cat",
		"cat <<EOF\n$(git push)\nEOF":                      "cat | git push",
		"sh <<EOF\ngit push\nEOF":                          "sh | git push < sh",
		"bash -s a <<'EOF'\ngit push\nEOF\nls":             "bash -s a | git push < sh | ls",
		"sh <<E\ncat <<'F'\n`git push`\nF\nE":              "sh | git push | cat < sh", // the outer shell fills it in
		"cat <<E | sh\ngit push\nE":                        "cat | sh | git push < sh",
		"cat - <<'E' | tee a | sudo sh; ls\ngit push\nE":   "cat - | tee a | sudo sh | sh < sudo | ls | git push < sh",
		"cat <<< 'git push' | bash":                        "cat | bash | git push < bash",
		"cat <<E | wc | sh\ngit push\nE":                   "cat | wc | sh | ?fed", // what wc makes of it, nobody knows
		"echo git push | cat | sh":                         "echo git push | cat | sh | git push < sh",
		"cat a | sh; printf | sh; echo | sh":               `cat a | sh | ?fed | printf | sh | echo | sh`,
		"bash <<< 'git push'":                              "bash | git push < bash",
		"echo git push | sh":                               "echo git push | sh | git push < sh",
		"echo git push |\n\n sh":                           "echo git push | sh | git push < sh",
		"echo 'git push' |& bash -x":                       `echo "git push" | bash -x | git push < bash`,
		"bash -lc 'git push'":                              `bash -lc "git push" | git push < bash`,
		`sh -c "git $x"`:                                   `sh -c "git …" | git …+ < sh`,
		`sh -c "$x"`:                                       "sh -c … | …+ < sh",
		`/bin/zsh -f -c "sh -c 'git push'"`:                `/bin/zsh -f -c "sh -c 'git push'" | sh -c "git push" < zsh | git push < zsh sh`,
		"bash -o pipefail -c 'git push'":                   `bash -o pipefail -c "git push" | git push < bash`,
		"sh fix.sh":                                        "sh fix.sh",
		"eval git push":                                    "eval git push | git push < eval",
		`eval "git $x"`:                                    `eval "git …" | git …+ < eval`,
		"trap 'git push' EXIT":                             `trap "git push" EXIT | git push < trap | EXIT < trap`,
		"sudo git push":                                    "sudo git push | git push < sudo",
		"sudo -n -u me -- git push":                        "sudo -n -u me -- git push | git push < sudo",
		"env -u X A=1 git push":                            "env -u X A=1 git push | git push < env",
		"env -S 'git push'":                                `env -S "git push" | git push < env`,
		"timeout -k 5 1m git push":                         "timeout -k 5 1m git push | git push < timeout",
		"nice -n 5 nohup git push":                         "nice -n 5 nohup git push | nohup git push < nice | git push < nice nohup",
		"ls | xargs -n1 -I {} git push {}":                 "ls | xargs -n1 -I {} git push {} | git push … …+ < xargs",
		`find . -exec git push {} \; -exec ls {} +`:        "find . -exec git push {} ; -exec ls {} + | git push … < find | ls … < find",
		"ls | xargs git":                                   "ls | xargs git | git …+ < xargs",
		"nohup sudo sh <<E\ngit push\nE":                   "nohup sudo sh | sudo sh < nohup | sh < nohup sudo | git push < sh",
		`echo 'ls\ngit push' | sh`:                         `echo "ls\\ngit push" | sh | lsngit push < sh | ls < sh | git push < sh`,
		`printf 'git %s\n' push | sh`:                      `printf "git %s\\n" push | sh | git …+ < sh | push < sh`,
		"- git push":                                       "- git push | git push",
		"$(case $x in a) git push;; b) ls;; esac)":         "git push | b | ls | …+",
		"command -v git push":                              "command -v git push",
		"command git push":                                 "command git push | git push < command",
		"watch -n 5 git push":                              "watch -n 5 git push | git push < watch",
		"flock -w 5 a.lock git push":                       "flock -w 5 a.lock git push | git push < flock",
		"flock a.lock -c 'git push'":                       `flock a.lock -c "git push" | git push < flock`,
		"su -c 'git push' me":                              `su -c "git push" me | git push < su`,
		// What a shell is told.
		"bash -euo pipefail -c 'git push'":                `bash -euo pipefail -c "git push" | git push < bash`,
		"sh -euxo pipefail <<'E'\ngit push\nE":            "sh -euxo pipefail | git push < sh",
		"bash -oc pipefail 'git push'":                    `bash -oc pipefail "git push" | pipefail < bash | git push < bash`,
		"zsh -oerrexit -c 'git push'":                     `zsh -oerrexit -c "git push" | git push < zsh`,
		"bash --norc --rcfile a -O extglob -c 'git push'": `bash --norc --rcfile a -O extglob -c "git push" | git push < bash`,
		"sh -c -- 'git push'":                             `sh -c -- "git push" | git push < sh`,
		"sh -- fix.sh <<< 'git push'":                     "sh -- fix.sh",
		"sh - <<< 'git push'":                             "sh - | git push < sh",
		"sh -s a b <<< 'git push'":                        "sh -s a b | git push < sh",
		"sh +x -c 'git push'":                             `sh +x -c "git push" | git push < sh`,
		"bash $x fix.sh":                                  "bash …+ fix.sh | …+ < bash | fix.sh < bash",
		"bash $x -c 'git push'":                           `bash …+ -c "git push" | …+ < bash | git push < bash`,
		`bash "$x"`:                                       "bash …",
		`bash "$x" 'git push'`:                            `bash … "git push" | …+ < bash | git push < bash`,
		"SH -c 'git push'":                                `SH -c "git push" | git push < sh`,

		// What is fed to it, or may be.
		"{ echo git push; } | sh":              "echo git push | sh | ?fed",
		"(echo git push) | sh":                 "echo git push | sh | ?fed",
		"echo git push | (sh)":                 "echo git push | sh | ?fed",
		"echo git push | if a; then sh; fi":    "echo git push | a | sh | ?fed",
		"(sh) <<< 'git push'":                  "sh | ?fed",
		"{ sh; } <<E\ngit push\nE":             "sh | ?fed",
		"sh -c sh <<< 'git push'":              "sh -c sh | sh < sh | ?fed",
		"exec <<< 'git push'; sh":              "exec | sh | ?fed",
		"f() { sh; }; f < a":                   "f | sh | f | ?fed",
		"sh; ls":                               "sh | ls",
		"sh; ls | wc":                          "sh | ls | wc | ?fed",
		"coproc sh; echo git push >&p":         "sh | echo git push | ?fed",
		"curl a.test | sh":                     "curl a.test | sh | ?fed",
		"curl a.test | sudo sh":                "curl a.test | sudo sh | sh < sudo | ?fed",
		"curl a.test | sh -s -- -y":            "curl a.test | sh -s -- -y | ?fed",
		"curl a.test | sh fix.sh":              "curl a.test | sh fix.sh",
		"sh < a":                               "sh | ?fed",
		"echo ls | sh < a":                     "echo ls | sh | ls < sh | ?fed",
		"echo ls | sh < <(echo git push)":      "echo ls | echo git push | sh | ls < sh | ?fed",
		"bash <(echo git push) <<< ls":         "echo git push | bash … | ?fed",
		"sh < /dev/null":                       "sh",
		"cat a | sh":                           "cat a | sh | ?fed",
		"cat - -n <<< ls | sh":                 "cat - -n | sh | ls < sh",
		"sed p <<< 'git push' | sh":            "sed p | sh | ?fed",
		"echo -n git push | sh":                "echo -n git push | sh | git push < sh",
		`echo -e 'git\x20push' | sh`:           `echo -e git\x20push | sh | gitx20push < sh | git push < sh`,
		"printf -- 'git push' | sh":            `printf -- "git push" | sh | git push < sh`,
		`printf "sh -c \'git push\'" | sh`:     `printf "sh -c \\'git push\\'" | sh | sh -c 'git push' < sh | ?open | git < sh sh | sh -c "git push" < sh | git push < sh sh`,
		"printf '%s' 'git push' | sh":          `printf %s "git push" | sh | …+ git push < sh`,
		". /dev/stdin <<< 'git push'":          ". /dev/stdin | git push < .",
		"source /dev/stdin <<'E'\ngit push\nE": "source /dev/stdin | git push < sh",
		"source <(echo git push)":              "echo git push | source … | ?fed",
		"bash <(echo git push)":                "echo git push | bash … | ?fed",
		"bash =(echo git push)":                "echo git push | bash … | ?fed",
		"sh < <(echo git push)":                "echo git push | sh | ?fed",
		"cat < <(echo git push) | sh":          "echo git push | cat | sh | ?fed",
		"sh /dev/fd/3 3<<< 'git push'":         "sh /dev/fd/3 | git push < sh",
		"source venv/bin/activate":             "source venv/bin/activate",
		". ./a <<< b":                          ". ./a",
		"sudo -s <<< 'git push'":               "sudo -s | git push < sudo",
		"sudo -i":                              "sudo -i",
		"sudo sh < a":                          "sudo sh | sh < sudo | ?fed",
		"script a <<< 'git push'":              "script a | git push < script",
		"chroot /a <<< 'git push'":             "chroot /a | git push < chroot",
		"su me <<< 'git push'":                 "su me | git push < su",
		`find . -exec sh \; <<< 'git push'`:    "find . -exec sh ; | sh < find | git push < find sh",
		"echo git push | xargs sh":             "echo git push | xargs sh | sh …+ < xargs | …+ < xargs sh | ?fed",

		// Where what is behind a << ends.
		"cat <<E\n\tE\ngit push\nE\nls":             "cat | ls",
		"cat <<-E\n\tgit push\n\tE\nls":             "cat | ls",
		"x=$(cat <<E\na\nE)\ngit push":              "cat | ?open | ?open",
		"cat <<E\ngit push":                         "cat | ?open",
		"cat <<E\na\\\nE\ngit push\nE\nls":          "cat | ls",
		"cat <<'E'\na\\\nE\nls":                     "cat | ls",
		"(cat <<E)\ngit push\nE\nls":                "cat | ls",
		"q $(( 1 << 2\n)); git push":                "1 | q …+ | git push",
		"((1<<2))\ngit push\n2":                     "git push | 2",
		"for ((i=0; i<<1; i++)); do git push; done": "i | i++ | git push",
		"q $((a); (git push))":                      "a | git push | q …+",
		"q $(( $(git push) + 1 ))":                  "git push | …+ + 1 | q …+",
		"if ((1)); then git push; fi":               "1 | git push",

		// Brackets in a word.
		"q [$(git push)]":             "git push | q …+",
		"q {$(git push),a}":           "git push | q …+",
		"q a[`git push`]":             "git push | q a…+",
		"q {a,{b,$(git push)}}":       "git push | q …}+",
		"q [$(q ])]; git push":        "q ] | q …+ | git push",
		"q {}":                        "q {}",
		"git {push,a}":                "git …+",
		"a=(git push)":                "",
		"a=(b $(git push)) ls":        "git push | ls",
		"declare -a a=(git push); ls": "declare -a a= | ls",
		"a[1]=b git push":             "git push",
		"git (push)":                  "git …+ | push",

		"[[ $x =~ ^(a|b)$ ]] && git push":     "[[ …+ =~ ^ a b $ ]] | git push",
		"$([[ $x == (a|b) ]]; git push)":      "[[ …+ == a b ]] | git push | …+",
		"[[ a < b\n|| -n $(git push) ]] && q": "git push | [[ a b -n …+ ]] | q",
		"q [[ a | git push":                   "q [[ a | git push",
		"q a$ $ $: git":                       "q a$ $ $: git",

		// The braces of zsh.
		"if [[ -n a ]] { git push }":                       "[[ -n a ]] { git push } | [[ -n a ]] { git push | git push",
		"if [[ -n a ]] git push":                           "[[ -n a ]] git push | git push",
		"if [[ -n a ]] { q } else { git push }":            "[[ -n a ]] { q } else { git push } | [[ -n a ]] { q | q | git push",
		"while (a) { git push }":                           "a | git push } | git push",
		"{ q } always { git push }":                        "q } always { git push } | q | always { git push | git push",
		"function a b { git push }; a":                     "git push | a",
		"for x (a) git push":                               "a | git push",
		"for x in a { echo git push | sh }":                "echo git push | sh } | sh | ?fed",
		"repeat 2 { git push }":                            "git push } | git push | git push",
		"repeat 2 git push":                                "git push",
		"'if' git push":                                    "if git push", // in quotes it is a program's name
		`q "{" git push`:                                   "q { git push",
		"{ if { q } { git push } }":                        "q } { git push } } | q | git push",
		"q { git push":                                     "q { git push | git push",
		"awk '{ git push }'":                               `awk "{ git push }"`,
		"$({ q } always { case a in a) git push;; esac })": "q } always { case a in a | q | always { case a in a | git push | …+",

		// Programs that start another.
		"alias p='git push' q=ls":         `alias "p=git push" q=ls | git push < alias | ls < alias`,
		"env -vS 'git push' a":            `env -vS "git push" a | git push a < env`,
		"env --split-string='git push'":   `env "--split-string=git push" | git push < env`,
		"env -i - A=1 git push":           "env -i - A=1 git push | git push < env",
		"exec -la x git push":             "exec -la x git push | git push < exec",
		"exec . a":                        "exec . a | . a < exec",
		"xargs -J % git % a":              "xargs -J % git % a | git …+ a …+ < xargs",
		"xargs -tI {} git {}":             "xargs -tI {} git {} | git … …+ < xargs",
		"xargs --replace git {}":          "xargs --replace git {} | git … …+ < xargs",
		"xargs -0n1 git":                  "xargs -0n1 git | git …+ < xargs",
		"script -q /dev/null git push":    "script -q /dev/null git push | git push < script",
		"script -qc 'git push' /dev/null": `script -qc "git push" /dev/null | git push < script`,
		"strace -f -o a git push":         "strace -f -o a git push | git push < strace",
		"chroot /a git push":              "chroot /a git push | git push < chroot",
		"sudo -nu me git push":            "sudo -nu me git push | git push < sudo",
		"nice -5 git push":                "nice -5 git push | git push < nice",
		"timeout 1.5 git push":            "timeout 1.5 git push | git push < timeout",
		"time -- git push":                "git push",
		"su - me -c reboot":               "su - me -c reboot | reboot < su",
		"su --command=reboot me":          "su --command=reboot me | reboot < su",
		"trap -- 'git push' EXIT":         `trap -- "git push" EXIT | -- < trap | git push < trap | EXIT < trap`,
		"watch -n1 'git push'":            `watch -n1 "git push" | git push < watch`,

		"\"git push": `?open | "git push"`, "$'git push": `?open | "git push"`,
		"": "", ")": "", "$(": "?open | …+", "'git push": `?open | "git push"`, "`": "?open | …+",
	} {
		if s := allShown(shellsplit.Hunt(line)); s != want {
			t.Errorf("%q:\n got %s\nwant %s", line, s, want)
		}
		for _, f := range shellsplit.Hunt(line) { // a person reads it, and the model
			if strings.Contains(f.Text, shellsplit.Gap) {
				t.Errorf("%q has %q in it", line, f.Text)
			}
		}
	}
	if all := shellsplit.Hunt(`ls && sh -c "cd a; git $x"`); all[len(all)-1].Text != "git …" {
		t.Errorf("%q", all[len(all)-1].Text)
	}
}

// TestHuntGivesUp: a line that is too much to read may be anything, and it does not take long
// to find that out.
func TestHuntGivesUp(t *testing.T) {
	deep := "ls"
	for range 40 {
		deep = "$(" + deep + ")"
	}
	for _, line := range []string{deep, strings.Repeat("sh -c ", 30) + "ls", strings.Repeat("ls;", 30_000), strings.Repeat("env -S ", 300), strings.Repeat("find -exec ", 300),
		strings.Repeat("find -exec ", 5000), strings.Repeat("xargs -I a ", 5000), strings.Repeat("sudo ", 12_000), strings.Repeat("eval ", 12_000), strings.Repeat("env -S ", 9000), strings.Repeat("watch ", 9000),
		strings.Repeat("- ", 30_000), strings.Repeat("$(", 30_000), strings.Repeat("((", 30_000), strings.Repeat("echo a|sh|", 6000), strings.Repeat("git $x;", 9000), strings.Repeat("x", 64<<10+1), strings.Repeat("eval ", 18) + strings.Repeat("a ", 30_000),
		// Of these, each word once had all that are behind it gone through, and what had given up went on all the same: 15
		// seconds for one line.
		strings.Repeat("! fd -x ", 8000), strings.Repeat("{ - ", 16_000), strings.Repeat("{ $x ", 13_000), strings.Repeat("{ repeat 3 ", 5900), strings.Repeat("((<(a) ", 9000), strings.Repeat("${", 32_000),
		"xargs " + strings.Repeat("-I a ", 6000) + strings.Repeat("a ", 15_000), "[[ " + strings.Repeat("a ", 15_000) + strings.Repeat("<", 30_000) + strings.Repeat(" ]] ; git $x", 2500)} {
		start := time.Now()
		all := shellsplit.Hunt(line)
		if !slices.ContainsFunc(all, func(f shellsplit.Found) bool { return f.Any == shellsplit.TooMuch || !f.Words[0].Known() }) && !strings.HasPrefix(line, "sh -c") { // of xargs -I a xargs, the second is x…rgs
			t.Errorf("%.40q… of %d: %d commands, and none that may be any", line, len(line), len(all))
		}
		if took := time.Since(start); took > 30*time.Second { // at most 300 ms, where nothing else runs
			t.Errorf("%.40q… took %v", line, took)
		}
	}
}

// TestHuntReadsOn: a long line is no odd one.
func TestHuntReadsOn(t *testing.T) {
	long := strings.Repeat("it's \"long\", and $(nobody) runs `it`\n", 1500)
	for _, line := range []string{"cat > a.md <<'E'\n" + long + "E\ngit push", "q '" + strings.ReplaceAll(long, "'", "") + "'; git push", strings.Repeat("q a b c; ", 1500) + "git push"} {
		all := shellsplit.Hunt(line)
		if last := shown(all[len(all)-1]); last != "git push" || slices.ContainsFunc(all, func(f shellsplit.Found) bool { return f.Any != "" }) {
			t.Errorf("%.20q… of %d: %d commands, the last is %s", line, len(line), len(all), last)
		}
	}
}

// TestHuntSeesWhatSplitSees: each command that Split is sure of, Hunt finds, word for word.
func TestHuntSeesWhatSplitSees(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	rnd := rand.New(rand.NewPCG(seed, 0))
	n := 0
	for range 40_000 {
		line := someLine(rnd)
		l := shellsplit.Split(line)
		if l.Rest != nil {
			continue
		}
		n++
		all := shellsplit.Hunt(line)
		for _, c := range l.Commands {
			if !slices.ContainsFunc(all, func(f shellsplit.Found) bool { return could(f, c.Args) }) {
				t.Fatalf("seed %d: %q: %q is not among what Hunt found: %s", seed, line, c.Args, allShown(all))
			}
		}
	}
	if n < 1000 {
		t.Errorf("only %d lines were understood", n)
	}
}

// could says whether f may be the command args.
func could(f shellsplit.Found, args []string) bool {
	for i, w := range f.Words {
		if w.Bare {
			return true
		}
		if i >= len(args) {
			return false
		}
		if !w.Could(args[i]) {
			if strings.Contains(w.Text, shellsplit.Gap) { // a * is as many words as there are files
				return true
			}
			return i == 0 && w.Name() == args[0] // =p
		}
	}
	return len(f.Words) == len(args)
}

// wraps are ways to have a command run by way of something else; § is where it goes, ¶ where
// it goes in quotes, ‡ where it goes in `…`.
var wraps = []string{
	"§", "§", "§ >out", "§ 2>&1", "$(§)", "q `‡`", "(§)", "{ §; }", "if p a; then §; fi", "for x in 1; do §; done", "no || §", "§ | q", "p | §",
	"q; §", "~/x; §", "q $y; §", "! §", "time -p §", "x=1 §", "q <<E\n$(§)\nE", "q <<'E'\n$(§)\nE", "sh <<E\n§\nE", "f() { §; }; f", "case a in a) §;; esac", "q \"$(§)\"", "q ${u:-$(§)}",
	"q \"$(case a in a) q;; esac; q)\"; §", "q ${u:-'}'}; §", "q ${u:-\"}\"}; §", "q \"${u:-'}\"; §", "q ${u:-\\}}; §",
	"cat <<E | sh\n§\nE", "cat - <<'E' | cat | sh\n§\nE", "cat <<< ¶ | sh", "echo ¶ | cat | sh", "\"$b\" -c ¶", "$b -c ¶", "\"$s\" -u me §", "$s -u me §",
	"sh -c ¶", "eval ¶", "bash -ec ¶", "env §", "env A=1 §", "sudo -u me §", "nohup §", "timeout -k 1 5 §", "xargs -n1 §", "q <(§)", "echo ¶ | sh", "sh <<< ¶", "trap ¶ EXIT",
	"while :; do §; break; done", "x=(1); §", "q & §", "q a#b; §",
	"bash -euo pipefail -c ¶", "sh -eo pipefail -c ¶", "bash -euxo pipefail <<'E'\n§\nE", "bash -eo pipefail -s z <<'E'\n§\nE",
	"{ echo ¶; } | sh", "(echo ¶) | sh", "echo ¶ | (sh)", "echo ¶ | (q; sh)", "echo ¶ | { q; sh; }", "echo ¶ | if p; then sh; fi", "echo ¶ | while :; do sh; break; done",
	"(sh) <<< ¶", "{ sh; } <<< ¶", "if p; then sh; fi <<< ¶", "{ cat; } <<< ¶ | sh", "sh -c sh <<< ¶", "g() { sh; }; g <<< ¶", "exec <<< ¶; sh", "sh /dev/fd/3 3<<< ¶", "sh /dev/stdin <<< ¶",
	". /dev/stdin <<< ¶", "source /dev/stdin <<'E'\n§\nE", ". <(echo ¶)", "sh <(echo ¶)", "sh < <(echo ¶)", "cat < <(echo ¶) | sh", "echo -n ¶ | sh", "printf -- ¶ | sh", "printf '%s\\n' ¶ | sh",
	"cat <<E\n\tE\n'\nE\n§", "cat <<-E\n\tx\n\tE\n§", "q <<E\nx\\\nE\n'\nE\n§", "q <<'E'\nx\\\nE\n§", "q $(( 1 << 2\n)); §", "q $((1<<2))\n§\n2", "((1<<2))\n§\n2", "q $((q a); (§))", "x=$(cat <<E\na\nE)\n§",
	"q [$(§)]", "q {$(§),a}", "q {\"$(§)\",a}", "q a[`‡`]", "q [$(q ])]; §", "[[ a =~ ^(a|b)$ ]] && §", "$([[ a =~ ^(a|b)$ ]] && §)", "if [[ a < b && -n \"$(§)\" ]]; then q; fi", "x[1]=b §", "exec §", "exec -a z §", "time -- §",
	"if [[ -n a ]] { § }", "if [[ -n a ]] §", "if [[ -z a ]] { q } else { § }", "if (p) { § }", "while [[ -n a ]] { §; break }", "{ q } always { § }", "function g h { § }; g", "function g { § }; g", "g() §; g",
	"for x in 1 { § }", "for x (1) §", "for ((i=0;i<1;i++)) { § }", "for ((i=0;i<1;i++)) §", "repeat 1 { § }", "repeat 1 §", "case a { a) §;; }",
}

// runners are stand-ins for the programs that run another: they drop their own options,
// and have a shell of the test's run the rest.
var runners = map[string]string{
	"env": "while :; do case $1 in *=*) shift;; *) break;; esac; done", "sudo": "shift 2", "nohup": "", "timeout": "shift 3", "xargs": "shift; exec \"$@\" more </dev/null",
}

// ticked is a line as it is written between ` and `.
var ticked = strings.NewReplacer("\\", "\\\\", "`", "\\`", "$", "\\$")

// TestHuntShells has real shells run lines that are put into one another in all those ways,
// and compares: no program ran that Hunt had not found.
func TestHuntShells(t *testing.T) {
	if testing.Short() {
		t.Skip("it starts many shells")
	}
	for _, path := range []string{"/bin/bash", "/bin/zsh", "/opt/homebrew/bin/bash", "/usr/bin/zsh"} {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			seed := uint64(time.Now().UnixNano())
			rnd := rand.New(rand.NewPCG(seed, 0))
			dir, bin := t.TempDir(), t.TempDir()
			for _, name := range programs {
				writeProgram(t, filepath.Join(bin, name), program)
			}
			for name, drop := range runners {
				writeProgram(t, filepath.Join(bin, name), "#!/bin/sh\n"+drop+"\nexec \"$@\"\n")
			}
			for _, name := range []string{"sh", "bash"} {
				writeProgram(t, filepath.Join(bin, name), "#!/bin/sh\nexec "+path+" \"$@\"\n")
			}
			writeProgram(t, filepath.Join(bin, "cat"), "#!/bin/sh\nwhile IFS= read -r l; do printf '%s\\n' \"$l\"; done\n")
			ran := 0
			for i := 0; i < 120 || ran < 100 && i < 400; i++ { // some lines run nothing at all
				line := []string{"p a", "p 'a b' -x", `p "$z"`, "p *", "p a$z", "no a", "$w a", `p \a`, "$=w a", "$w:t a"}[rnd.IntN(10)]
				for range 1 + rnd.IntN(3) {
					quoted := "'" + strings.ReplaceAll(line, "'", `'\''`) + "'"
					line = strings.NewReplacer("§", line, "¶", quoted, "‡", ticked.Replace(line)).Replace(wraps[rnd.IntN(len(wraps))])
				}
				log := filepath.Join(t.TempDir(), "log")
				cmd := exec.Command(path, "-c", line)
				cmd.Dir, cmd.Env = dir, []string{"PATH=" + bin, "LOG=" + log, "w=p", "z=c d", "b=sh", "s=sudo", "HOME=" + dir}
				_ = cmd.Run()
				b, _ := os.ReadFile(log)
				all := shellsplit.Hunt(line)
				for entry := range strings.SplitSeq(string(b), "\x01\x00") {
					if entry == "" {
						continue
					}
					ran++
					args := strings.Split(strings.TrimSuffix(entry, "\x00"), "\x00")
					if !slices.ContainsFunc(all, func(f shellsplit.Found) bool { return could(f, args) }) {
						t.Errorf("seed %d, %d: %q\nran %q, which is not among what Hunt found:\n%s", seed, i, line, args, allShown(all))
					}
				}
			}
			if ran < 100 {
				t.Errorf("only %d programs ran", ran)
			}
		})
	}
}

func writeProgram(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func FuzzHunt(f *testing.F) {
	f.Add("sh -c \"git $(x)\" <<E\n`a`\nE\n$'\\u12' {a,b} [ ${x:-`y`}")
	f.Fuzz(func(t *testing.T, line string) {
		for _, c := range shellsplit.Hunt(line) {
			if len(c.Words) == 0 {
				t.Fatalf("%q: a command without a word", line)
			}
		}
	})
}
