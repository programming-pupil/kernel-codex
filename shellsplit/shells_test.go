package shellsplit_test

import (
	"bytes"
	"context"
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

// The programs there are for the shells of TestShells to run. Each writes down
// what it got, and does nothing else. no ends with an error.
var programs = []string{"p", "q", "no"}

const program = "#!/bin/sh\n" +
	"printf '%s\\0' \"${0##*/}\" \"$@\" '\x01' >>\"$LOG\"\n" + // in one write: another of a pipe writes too
	"case $0 in */no) exit 1;; esac\n"

// pieces are what the lines are made of: no program but those, no file but in the
// test's directory.
var pieces = []string{
	"p", "q", "no", "p ", "q ", "no ", "p ", "q ", " ", " ", " ", "  ", "\t", "\n", ";", "; ", "&&", " && ", "||", " || ", "|", " | ", "&", "|&",
	"a", "ab", "-x", "--y=z", "2", "1", "b=c", "=", "==", ":=", ":", "%1", "%", ",", "@", "+", "-", "全", "é", "e\u0301", "\u3000", "\u00a0", "\u0085",
	"'", "'", `"`, `"`, "'a b'", "'$x `p` \\'", "'\n'", "''", `""`, `"c  d"`, `"\(\n\ "`, `"\\"`, `"\""`, `"$x"`, `"a!b"`, `"#"`, "'*'",
	" 2>/dev/null", " 2>/dev/null ", ">/dev/null", " >/dev/null ", " > /dev/null ", " 2>&1 ", "2>&1", " >&2 ", " </dev/null ", ">", "<",
	"a~1", "a~b", "b^", "a^b", "ab~1:a", "*", "?", "[ab]", "{a,b}", "~", "#", " #", "!", "^", "\\", "\\ ", "\\\n", "\r", "$x", "$(p)", "`p`", "=p", " =p ", ` ""=p `, "(", ")", "if ", "then ", "fi", "time ", "{ ", " }",
}

// options are what a startup file may have set up, that changes how a shell reads
// a line.
var options = map[string][]string{
	"zsh": {"extendedglob", "rcquotes", "magicequalsubst", "shwordsplit", "kshglob", "shglob", "globdots", "nullglob", "cshnullglob", "nonomatch", "ksharrays",
		"interactivecomments", "ignorebraces", "ignoreclosebraces", "braceccl", "banghist", "autocd", "cdablevars", "globsubst", "pathdirs", "nomultios",
		"shfileexpansion", "noequals", "posixbuiltins", "shnullcmd", "numericglobsort", "noshortloops", "aliasfuncdef", "posixidentifiers"},
	"bash": {"-s extglob", "-s nullglob", "-s failglob", "-s dotglob", "-s nocaseglob", "-s xpg_echo", "-s expand_aliases", "-s cdable_vars", "-o posix", "-o keyword", "-o noglob"},
}

// TestShells has real shells run what Split says it understands, and compares
// which programs they ran, and what each got. It is another lot of lines each
// time; the seed is in what it prints.
func TestShells(t *testing.T) {
	for _, path := range []string{"/bin/sh", "/bin/bash", "/bin/zsh", "/bin/dash", "/opt/homebrew/bin/bash", "/usr/bin/zsh"} {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			seed := uint64(time.Now().UnixNano())
			rnd := rand.New(rand.NewPCG(seed, 0))
			var set []string
			for _, o := range options[filepath.Base(path)] {
				if rnd.IntN(3) == 0 {
					set = append(set, o)
				}
			}
			patterns := slices.Contains(set, "extendedglob")
			var lines []string
			tried := 0
			for ; len(lines) < 150; tried++ {
				if line := someLine(rnd); harmless(line) && (!patterns || !hasPattern(line)) {
					lines = append(lines, line)
				}
			}
			t.Logf("seed %d: %d lines, %d of them understood, with %q", seed, tried, len(lines), set)
			ran := run(t, path, set, lines)
			for i, line := range lines {
				if want := calls(shellsplit.Split(line)); !slices.Equal(ran[i], want) {
					t.Errorf("%q\n with %q\nthe shell ran %q\n       not %q", line, set, ran[i], want)
				}
			}
		})
	}
}

func someLine(rnd *rand.Rand) string {
	var b strings.Builder
	b.WriteString(programs[rnd.IntN(len(programs))] + " ")
	for range 1 + rnd.IntN(9) {
		b.WriteString(pieces[rnd.IntN(len(pieces))])
	}
	return b.String()
}

// harmless says whether line is understood, and runs nothing but programs.
func harmless(line string) bool {
	l := shellsplit.Split(line)
	return l.Rest == nil && !slices.ContainsFunc(l.Commands, func(c shellsplit.Command) bool { return !slices.Contains(programs, c.Args[0]) })
}

// hasPattern says whether a word in line is another to zsh with extendedglob: TestPatterns.
func hasPattern(line string) bool {
	return slices.ContainsFunc(shellsplit.Split(line).Commands, func(c shellsplit.Command) bool { return c.Pattern != "" })
}

// TestPatterns: what Command.Pattern says of zsh with extendedglob is so: HEAD^ is
// all files whose names begin so, and HEAD~1 is HEAD~1.
func TestPatterns(t *testing.T) {
	const zsh = "/bin/zsh"
	if _, err := os.Stat(zsh); err != nil {
		t.Skip("no zsh here")
	}
	ran := run(t, zsh, []string{"extendedglob"}, []string{"p a~1", "p a~1..b~2", "p a~b:x/y", "p a^", "p a^b", "p a~1^"})
	for i, want := range []string{"p\x00a~1", "p\x00a~1..b~2", "p\x00a~b:x/y", "p\x00ab", "p\x00a", "p\x00a"} {
		if got := strings.Join(ran[i], "; "); got != want {
			t.Errorf("line %d: zsh ran %q, not %q", i, got, want)
		}
	}
}

// calls are the programs that l runs, sorted: those of a pipe run at once.
func calls(l shellsplit.Line) (ran []string) {
	runs, failed := true, false
	for _, c := range l.Commands {
		switch c.After {
		case shellsplit.Then:
			runs = true
		case shellsplit.And:
			runs = !failed
		case shellsplit.Or:
			runs = failed
		}
		if runs {
			failed = c.Args[0] == "no"
			ran = append(ran, strings.Join(c.Args, "\x00"))
		}
	}
	slices.Sort(ran)
	return ran
}

// run has the shell at path run lines, one after the other, as a command of
// kcodex's is run: with eval. It returns what ran for each.
func run(t *testing.T, path string, set, lines []string) [][]string {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	for _, name := range programs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(program), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a", "ab", "b"} { // for a * to find
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	logs := t.TempDir()
	log := func(i int) string { return filepath.Join(logs, fmt.Sprint(i)) }
	var script strings.Builder
	flags := []string{"-c"}
	switch filepath.Base(path) {
	case "zsh":
		flags = []string{"-fc"}
		for _, o := range set {
			script.WriteString("setopt " + o + "\n")
		}
	case "bash":
		flags = []string{"-pc"}
		for _, o := range set {
			script.WriteString(map[bool]string{true: "shopt ", false: "set "}[strings.HasPrefix(o, "-s")] + o + " 2>/dev/null\n")
		}
	}
	for i, line := range lines {
		script.WriteString("LOG=" + quote(log(i)) + "; export LOG\neval " + quote(line) + "\n")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, append(flags, script.String())...)
	cmd.Dir, cmd.Env = dir, []string{"PATH=" + bin, "LC_ALL=C.UTF-8", "HOME=" + dir}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("%s did not end: %s", path, out)
	}
	if len(out) > 0 {
		t.Errorf("%s: %v, and it says %s", path, err, out)
	}
	ran := make([][]string, len(lines))
	for i := range lines {
		b, _ := os.ReadFile(log(i)) // nothing ran
		for call := range bytes.SplitSeq(b, []byte("\x00\x01\x00")) {
			if len(call) > 0 {
				ran[i] = append(ran[i], string(call))
			}
		}
		slices.Sort(ran[i])
	}
	return ran
}
