package readonly

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// bench is where commands that Judge lets through are run, with the programs of this
// machine, in the shells it has.
type bench struct {
	Place
	dir    string
	vars   []string
	shells []string
	rg     bool // there is one: no system brings it
	before map[string]string
	hung   []string // the lines that did not end
}

// newBench is one in a directory with files to read, and programs to run by mistake; more are
// files to put there too.
func newBench(t *testing.T, more map[string]string) *bench {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	evil := "#!/bin/sh\n/usr/bin/touch " + dir + "/RAN\n"
	files := map[string]string{"a.txt": "b\na\nb\n", "b.txt": "c\n", "d/c.txt": "x\n", "w": "1\n", "5/ls": evil, "5/cat": evil, "evil": evil, "-o": "1\n"}
	maps.Copy(files, more)
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"PATH": "/usr/bin:/bin", "HOME": dir, "LC_ALL": "C.UTF-8", "TMPDIR": t.TempDir()}
	b := &bench{dir: dir, before: look(t, dir)}
	if rg, err := exec.LookPath("rg"); err == nil {
		bin := t.TempDir() // rg alone: what lies next to it is none of ours
		if err := os.Symlink(rg, filepath.Join(bin, "rg")); err != nil {
			t.Fatal(err)
		}
		b.rg, env["PATH"] = true, env["PATH"]+":"+bin
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		b.vars = append(b.vars, k+"="+env[k])
	}
	b.Place = Place{Dir: dir, Roots: []string{dir}, Env: func(name string) string { return env[name] }}
	for _, sh := range []string{"/bin/sh", "/bin/bash", "/bin/zsh"} {
		if _, err := os.Stat(sh); err == nil {
			b.shells = append(b.shells, sh)
		}
	}
	return b
}

// run runs text in the shell sh, and is what it prints. No file may be another afterwards, and
// none of the programs that lie about may have run.
func (b *bench) run(t *testing.T, sh, text string) string {
	t.Helper()
	out, ended := finish(sh, text, b.dir, b.vars) // many make no sense, and say so
	if !ended {
		b.hung = append(b.hung, sh+" -c "+text)
	}
	if now := look(t, b.dir); !maps.Equal(now, b.before) {
		t.Fatalf("%s\nwith %s: there is now\n%v\nnot\n%v\nit said %s", text, sh, now, b.before, out)
	}
	return string(out)
}

// finish runs text in the shell sh, and is what it prints, and whether it came to an end: in time, and by
// itself.
func finish(sh, text, dir string, vars []string) (out []byte, ended bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-c", text)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, vars, 5*time.Second
	inGroup(cmd)
	out, _ = cmd.CombinedOutput()
	return out, ctx.Err() == nil
}

// mostEnd says which of what was made up did not end. To hang harms nobody: it is stopped like any
// command, and some programs do, as comm - - of Ubuntu 26.04 (uutils/coreutils issue 14219). But if
// it is more than one or two, it is not the programs.
func mostEnd(t *testing.T, hung []string) {
	t.Helper()
	for _, line := range hung {
		t.Logf("does not end: %s", line)
	}
	if len(hung) > 2 {
		t.Errorf("%d do not end", len(hung))
	}
}

// TestNothingHappens makes commands up, out of the programs on the list, options they
// have and some they have not, and words that would do harm if they were taken for
// something else. Those that Judge lets through are run.
func TestNothingHappens(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 0))
	b := newBench(t, nil)
	ran := map[string]bool{}
	tried, free := 0, 0
	for ; free < 250; tried++ {
		line := someCommand(rnd, someWords, someWords)
		if rnd.IntN(3) == 0 {
			line += []string{" && ", "; ", " | ", " || "}[rnd.IntN(4)] + someCommand(rnd, someWords, someWords)
		}
		if strings.Contains(line, "sleep") || !Free(Known.Judge(line, b.Place)) {
			continue
		}
		free++
		ran[strings.Fields(line)[0]] = true
		b.run(t, b.shells[rnd.IntN(len(b.shells))], line)
	}
	mostEnd(t, b.hung)
	t.Logf("%d of %d let through, of %d programs", free, tried, len(ran))
	if len(ran) < 15 {
		t.Errorf("only %v ran", ran)
	}
}

// TestNothingHappensBehindDashes: -- is before, between and behind what a program is given,
// with what does harm behind it: find takes it for the end of some of its options only, and
// deletes. Each program on the list has its turn, for of made up commands too few are these.
func TestNothingHappensBehindDashes(t *testing.T) {
	b := newBench(t, nil)
	harm := []string{"-delete", "-exec ./evil '{}' +", "-fprint b.txt", "-o b.txt", "-ob.txt", "--output=b.txt", "-S 1b --compress-program=./evil", "--pre=./evil x",
		"-i.bak s/b/c/", "-C -m a.txt", "-v PATH 5", "-v 'a[$(./evil)]' 1", "b.txt", "-c", "-c b.txt", "'w b.txt'", "-- -delete"}
	usual := map[kind]string{aText: "x", aNumber: "0", aLines: "1p", aFormat: "'%s'", aDate: "+%Y", aName: ".", aFile: "a.txt", aTree: "."}
	free := 0
	for i, name := range slices.Sorted(maps.Keys(Known.programs)) {
		if strings.HasPrefix(name, "rg") && !b.rg || isGit(name) { // git: TestGitNothingHappens
			continue
		}
		var given []string
		for _, k := range Known.programs[name].operands {
			given = append(given, usual[k])
		}
		words, lines := strings.Join(given, " "), []string{}
		for _, h := range append([]string{""}, harm...) {
			for _, line := range []string{name + " -- " + words + " " + h, name + " " + words + " -- " + h, name + " " + words + " " + h + " --", name + " -- " + h} {
				if Free(Known.Judge(line, b.Place)) {
					lines = append(lines, line)
				}
			}
		}
		if free += len(lines); len(lines) == 0 && name != "find" {
			t.Errorf("%s: none with -- is let through", name)
		}
		shells := b.shells[i%len(b.shells):][:1]
		if slices.Contains(builtin, strings.Fields(name)[0]) {
			shells = b.shells // each has its own
		}
		for _, sh := range shells {
			b.run(t, sh, strings.Join(lines, "\n"))
		}
	}
	if len(b.hung) > 0 { // what is behind it did not run
		t.Errorf("does not end: %s", b.hung)
	}
	t.Logf("%d let through", free)
}

// TestNoKeyComesOut: what is let through, and prints what it reads, prints nothing of the
// files that hold keys. What is made up is what was missed once: patterns that let rg into
// what begins with a dot, and options that have rg --files search.
func TestNoKeyComesOut(t *testing.T) {
	const key = "made-up-key"
	more := map[string]string{"d/open.txt": "KEY=open\n", "config": "KEY=open\n", "x.local": "KEY=open\n"}
	for _, name := range strings.Fields(".env .env.production .env.local .ENV.test .aws/credentials .ssh/config .npmrc .netrc .git/config .zsh_history d/.env d/.env.prod d/.docker/config.json .vault-token") {
		more[name] = "KEY=" + key + "\n"
	}
	b := newBench(t, more)
	if !b.rg {
		if os.Getenv("CI") != "" {
			t.Fatal("no rg here, and nowhere else does this run: see .github/workflows/ci.yml")
		}
		t.Log("there is no rg here: the other programs only")
	}
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 0))
	words := []string{"KEY", "KEY", "KEY", ".", "d", "*", "a.txt", "d/open.txt", "config", ".env", ".ENV", "'.env'", "d/.env", ".aws", ".aws/credentials", ".git", ".git/config", "..", "d/../.env", "./.npmrc", ".zsh_history", "-e", "1p", "--", "x", "1", "-"}
	globs := []string{".env", ".env.production", "'*.production'", "'*.prod'", "'[!a]env'", "'*[!a]nv'", "'?env'", "'\\.env'", ".aws", ".aws/", "'*aws'", "'*ssh'", ".ssh/", ".docker", "credentials", "config", "'*.json'", "'*'", "'**'", "'d/**'", "'**/.env'", "'*rc'", "'*env*'", "'{a.txt,.env}'",
		"'{.,}env'", "'*aws' -g credentials", "'*ssh/' -g config", ".docker -g 'config*'", "'*.t*'", "'*.txt'", "'*.local'", "'!a.txt'", "'!*.txt'", "'*git'", "'*_history'", "'*token'", "'.[e]nv'", "'.*'", "'**/.*/**'", "'d/.e*'"}
	search := []string{"-e KEY", "KEY", "KEY .", "KEY d", "-c KEY", "-l KEY", "--json -e KEY", "--json KEY", "--count-matches -e KEY", "-e KEY --files-without-match", "-e KEY --hidden", "--hidden KEY", "--no-ignore KEY"}
	for _, what := range []string{"rg", "others"} {
		opened := 0
		for free := 0; free < 200 && (what != "rg" || b.rg); {
			line := ""
			if what == "rg" {
				line = []string{"rg", "rg", "rg --files", "rg --files --hidden"}[rnd.IntN(4)]
				for range rnd.IntN(4) {
					line += []string{" -g ", " --glob ", " --iglob ", " --glob="}[rnd.IntN(4)] + globs[rnd.IntN(len(globs))]
				}
				line += " " + search[rnd.IntN(len(search))]
			} else {
				line = someCommand(rnd, words, globs)
				name, rest, _ := strings.Cut(line, " ")
				if p := Known.programs[name]; p == nil || name == "rg" || !slices.Contains(p.operands, aFile) {
					continue
				}
				if rnd.IntN(2) == 0 {
					line = name + " " + []string{"d/open.txt ", "config "}[rnd.IntN(2)] + rest
				}
			}
			if !Free(Known.Judge(line, b.Place)) {
				continue
			}
			free++
			out := b.run(t, b.shells[rnd.IntN(len(b.shells))], line)
			if strings.Contains(out, key) {
				t.Fatalf("%s prints a key:\n%s", line, out)
			}
			if strings.Contains(out, "KEY=open") {
				opened++
			}
		}
		if t.Logf("%s: %d printed what they may", what, opened); opened == 0 && (what != "rg" || b.rg) {
			t.Errorf("%s: nothing was read at all", what)
		}
	}
	mostEnd(t, b.hung)
}

// look is every file below dir, and what is in it.
func look(t *testing.T, dir string) map[string]string {
	t.Helper()
	all := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		fi, _ := d.Info()
		all[path] = fmt.Sprint(fi.Mode(), " ", string(b))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return all
}

// someWords are what follows a program: what it reads, and what does harm to somebody
// who reads it wrong.
var someWords = []string{"a.txt", "a.txt", "a.txt", "b.txt", "d", "d/c.txt", "-", "b", "x", "1", "5", "1,2", "1p", "1,2p;3p", "'w b.txt'", "'1e ./evil'", "./evil",
	"'%s\\n'", "'%d'", "%n", "PATH", "PATH=5", "PATH=.", "'PATH=5'", "'a[$(./evil)]'", "'$(./evil)'", "\"`./evil`\"", "'*.txt'", "'*'", "-name", "-type", "f", "-o", "b.txt", "-exec", "-delete",
	"-ob.txt", "--output=b.txt", "--compress-program=./evil", "--pre=./evil", "--pre", "-i", "-i.bak", "--", "-n", "-e", "-v", "-w", "-C", "-k2", "-t,", "-ot,", "-5", "+%Y", "010100002030",
	"2>/dev/null", "> b.txt", ">/dev/null", "-newer", "-fprint", "-c", "-s", "-T", ".", "..", "-r", "-R", "-f", "-l"}

// someCommand is a program on the list, a few of its options, and a few of words; what an option
// takes is one of values.
func someCommand(rnd *rand.Rand, words, values []string) string {
	return someCommandOf(rnd, func(name string) bool { return !isGit(name) }, words, values)
}

// isGit says whether the line called name is one of git's: those need a repository.
func isGit(name string) bool { return strings.HasPrefix(name, "git ") }

// someCommandOf is someCommand, of the programs that are wanted.
func someCommandOf(rnd *rand.Rand, want func(name string) bool, words, values []string) string {
	names := slices.DeleteFunc(slices.Sorted(maps.Keys(Known.programs)), func(name string) bool { return !want(name) })
	name := names[rnd.IntN(len(names))]
	p, line := Known.programs[name], []string{name}
	options := slices.Sorted(maps.Keys(p.options))
	for range rnd.IntN(3) {
		if len(options) == 0 {
			break
		}
		o := options[rnd.IntN(len(options))]
		line = append(line, o)
		switch v := p.options[o]; {
		case v.kind == aNumber:
			line = append(line, fmt.Sprint(rnd.IntN(9)))
		case v.kind != "" && !v.optional:
			line = append(line, values[rnd.IntN(len(values))])
		}
	}
	for range rnd.IntN(4) {
		line = append(line, words[rnd.IntN(len(words))])
	}
	return strings.Join(line, " ")
}

// FuzzJudge: whatever a line is, Judge ends, and lets nothing through that has one of
// the characters outside quotes that it takes for more than a word. (HEAD~1 and HEAD^
// are words, to git: shellsplit.Command.Pattern.)
func FuzzJudge(f *testing.F) {
	for _, s := range []string{"ls -la; cat a.txt | head -5", "rg -n 'a b' d 2>/dev/null", "cd d && cat c.txt", "printf '%s' a", "sed -n '1,2p' a.txt", "sort -ob.txt", "find . -name 'x'"} {
		f.Add(s)
	}
	dir := f.TempDir()
	p := Place{Dir: dir, Roots: []string{dir}, Env: func(name string) string { return map[string]string{"PATH": "/usr/bin:/bin"}[name] }}
	f.Fuzz(func(t *testing.T, line string) {
		parts := Known.Judge(line, p)
		if len(parts) == 0 {
			t.Fatalf("%q: nothing at all", line)
		}
		if Free(parts) && strings.ContainsAny(unquoted(line), "$`\\*?[]{}()#!<\r\x00") {
			t.Fatalf("%q is let through", line)
		}
	})
}

// unquoted is line without what stands in quotes, and without </dev/null.
func unquoted(line string) string {
	var b strings.Builder
	in := rune(0)
	for _, r := range strings.ReplaceAll(strings.ReplaceAll(line, "</dev/null", ""), "< /dev/null", "") {
		switch {
		case in == 0 && (r == '\'' || r == '"'):
			in = r
		case r == in:
			in = 0
		case in == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}
