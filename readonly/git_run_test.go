package readonly

import (
	"bytes"
	"cmp"
	"context"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/internal/linetest"
)

// Lesson 112: git, run. Everything here is in directories of the test's own, with none of
// the user's settings; what the repositories have git start is one script, and it touches
// a file.

// gitBench is a repository in which something has changed since the last commit, a file is
// only thought to have, and another repository is a submodule.
type gitBench struct {
	*bench
	git  string
	ran  string // what the script touches
	evil string // the script
}

func newGitBench(t *testing.T) *gitBench {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git here")
	}
	b := newBench(t, map[string]string{"sub/s.txt": "s\n", ".gitattributes": "* diff=f filter=f\n", "sub/.gitattributes": "* diff=f filter=f\n"})
	g := &gitBench{bench: b, git: git, ran: filepath.Join(t.TempDir(), "RAN"), evil: filepath.Join(t.TempDir(), "evil")}
	g.write(t, g.evil, "#!/bin/sh\n/usr/bin/touch "+g.ran+"\n/bin/cat 2>/dev/null\n")
	gittest.Commit(t, filepath.Join(b.dir, "sub"))
	gittest.Commit(t, b.dir)
	g.write(t, filepath.Join(b.dir, "sub", "s.txt"), "t\n")
	for _, args := range [][]string{{"tag", "v1"}, {"branch", "other"}, {"remote", "add", "origin", filepath.Join(b.dir, "nowhere")}} {
		gittest.Run(t, b.dir, args...)
	}
	g.write(t, filepath.Join(b.dir, "b.txt"), "changed\n")
	gittest.Run(t, b.dir, "stash")
	g.write(t, filepath.Join(b.dir, "a.txt"), "a\nb\nb\n") // as long as before: git has to read it
	g.env(nil)
	g.touch(t)
	return g
}

func (g *gitBench) write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// env has the place, and what runs in it, with more in the environment.
func (g *gitBench) env(more map[string]string) {
	env := map[string]string{"PATH": filepath.Dir(g.git) + ":/usr/bin:/bin", "HOME": g.dir + "-home", "LC_ALL": "C.UTF-8", "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.DevNull, "GIT_PAGER": "cat"}
	maps.Copy(env, more)
	g.vars, g.Names = nil, slices.Sorted(maps.Keys(env))
	for _, name := range g.Names {
		g.vars = append(g.vars, name+"="+env[name])
	}
	vars := g.vars
	g.Env = func(name string) string { return env[name] }
	g.Git = func(path, dir string) (gitrepo.Repo, error) {
		return gitrepo.Git{Path: path, Env: vars, Roots: g.Roots}.Look(context.Background(), dir)
	}
	g.Shown = func(path, dir string, options, rest []string) ([]string, error) {
		return gitrepo.Git{Path: path, Env: vars}.Shown(context.Background(), dir, options, rest)
	}
}

// touch has git think that files may have changed: it reads them again then, and notes
// in its index that they have not.
func (g *gitBench) touch(t *testing.T) {
	t.Helper()
	at := time.Now().Add(-time.Duration(rand.Int64N(int64(1000 * time.Hour))))
	for _, name := range []string{"d/c.txt", "w", "sub/.gitattributes"} {
		if err := os.Chtimes(filepath.Join(g.dir, name), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// did runs text and says whether the script ran; calm, with the second lock on.
func (g *gitBench) did(t *testing.T, text string, calm bool) bool {
	t.Helper()
	g.touch(t)
	_ = os.Remove(g.ran)
	cmd := exec.Command("/bin/sh", "-c", text)
	cmd.Dir, cmd.Env = g.dir, append(slices.Clone(g.vars), "RAN="+g.ran)
	if calm {
		cmd.Env = append(cmd.Env, gitrepo.Calm(g.Env)...)
	}
	_ = cmd.Run()
	_, err := os.Stat(g.ran)
	return err == nil
}

// looks is one command for each line of the list that is git's, and a few more that print what
// is in files.
func looks() []string {
	lines := []string{"git diff --stat", "git diff --cached", "git diff HEAD~0", "git log -p -2", "git log -1 --stat", "git show HEAD:a.txt", "git status --short --ignored", "git branch -avv", "git describe --always --dirty", "git log -1 --format=%h"}
	usual := map[kind]string{aText: "b", aRev: "HEAD"}
	for _, name := range slices.Sorted(maps.Keys(Known.programs)) {
		if !isGit(name) {
			continue
		}
		line := []string{name}
		for _, k := range Known.programs[name].operands {
			line = append(line, usual[k])
		}
		switch name {
		case "git status", "git diff", "git log", "git ls-files":
			line = line[:1]
		case "git blame", "git check-ignore":
			line[1] = "a.txt"
		case "git cat-file":
			line[1] = "-p HEAD"
		case "git remote get-url":
			line[1] = "origin"
		}
		lines = append(lines, strings.Join(line, " "))
	}
	return lines
}

// TestGitStartsNothing plants each of the ways that are known for a repository to have git
// start a program, and says of each line on the list whether it does. A line that is let
// through does not, though it is run without Calm: the first lock holds by itself. And that
// the second does for what it is there for is tried without the first. Nor does the looking
// itself start anything.
func TestGitStartsNothing(t *testing.T) {
	type plant struct {
		name  string
		calm  bool // Calm is for that
		setup func(t *testing.T, g *gitBench)
	}
	old := func(t *testing.T, g *gitBench) {
		g.write(t, g.dir+"/old/s.txt", "s\n")
		g.write(t, g.dir+"/old/.gitattributes", "* diff=f\n")
		gittest.Commit(t, g.dir+"/old")
		for _, args := range []string{"add old", "commit -qm two", "rm -q --cached old", "commit -qm three"} {
			gittest.Run(t, g.dir, strings.Split(args, " ")...)
		}
		g.set(t, g.dir+"/old", "[diff \"f\"]\n\ttextconv = EVIL\n")
	}
	config := func(text string) func(*testing.T, *gitBench) {
		return func(t *testing.T, g *gitBench) { g.set(t, g.dir, text) }
	}
	plants := []plant{
		{"core.fsmonitor", true, config("[core]\n\tfsmonitor = EVIL\n")},
		{"core.fsmonitor, included", true, func(t *testing.T, g *gitBench) {
			g.set(t, g.dir, "[include]\n\tpath = ../inc\n")
			g.write(t, g.dir+"/inc", "[core]\n\tfsmonitor = "+g.evil+"\n")
		}},
		{"core.fsmonitor, in a submodule", true, func(t *testing.T, g *gitBench) { g.set(t, g.dir+"/sub", "[core]\n\tfsmonitor = EVIL\n") }},
		{"post-index-change", true, func(t *testing.T, g *gitBench) {
			g.write(t, g.dir+"/.git/hooks/post-index-change", "#!/bin/sh\n"+g.evil+"\n")
		}},
		{"core.hooksPath", true, func(t *testing.T, g *gitBench) {
			g.set(t, g.dir, "[core]\n\thooksPath = d/hk\n")
			g.write(t, g.dir+"/d/hk/post-index-change", "#!/bin/sh\n"+g.evil+"\n")
		}},
		{"hook.*.command", true, config("[hook \"x\"]\n\tevent = post-index-change\n\tcommand = EVIL\n")},
		{"filter.*.clean", false, config("[filter \"f\"]\n\tclean = EVIL\n")},
		{"filter.*.process", false, config("[filter \"f\"]\n\tprocess = EVIL\n")},
		{"filter.*.clean, in a submodule", false, func(t *testing.T, g *gitBench) { g.set(t, g.dir+"/sub", "[filter \"f\"]\n\tclean = EVIL\n") }},
		{"filter.*.clean, in a submodule with its files elsewhere", false, func(t *testing.T, g *gitBench) {
			to := filepath.Join(t.TempDir(), "elsewhere")
			g.write(t, to+"/s.txt", "u\n")
			g.write(t, to+"/.gitattributes", "* filter=f\n")
			g.set(t, g.dir+"/sub", "[core]\n\tworktree = "+to+"\n[filter \"f\"]\n\tclean = EVIL\n")
		}},
		{"diff.*.textconv, in what was a submodule", false, func(t *testing.T, g *gitBench) {
			old(t, g)
			g.set(t, g.dir, "[diff]\n\tsubmodule = diff\n")
		}},
		{"diff.*.textconv, in what was a submodule, and the user has it so", true, func(t *testing.T, g *gitBench) {
			old(t, g)
			g.write(t, g.dir+"-home/config", "[diff]\n\tsubmodule = diff\n")
			g.env(map[string]string{"GIT_CONFIG_GLOBAL": g.dir + "-home/config"})
		}},
		{"diff.external", false, config("[diff]\n\texternal = EVIL\n")},
		{"diff.*.command", false, config("[diff \"f\"]\n\tcommand = EVIL\n")},
		{"diff.*.textconv", false, config("[diff \"f\"]\n\ttextconv = EVIL\n")},
	}
	for _, p := range plants {
		t.Run(p.name, func(t *testing.T) {
			t.Parallel()
			g := newGitBench(t)
			for _, line := range looks() { // in a repository without it, all of them are let through
				if parts := Known.Judge(line, g.Place); !Free(parts) {
					t.Errorf("%s: %s", line, parts[0].Why)
				}
			}
			p.setup(t, g)
			own, n := strings.HasSuffix(p.name, "the user has it so"), 0 // nobody is asked then: Calm is all there is
			for _, line := range looks() {
				_ = os.Remove(g.ran)
				parts := Known.Judge(line, g.Place)
				if free := Free(parts); free != own && line != "git --version" {
					t.Errorf("%s: let through %v: %s", line, free, parts[0].Why)
				}
				if _, err := os.Stat(g.ran); err == nil {
					t.Errorf("%s: looking starts it", line)
				}
				if g.did(t, line, false) {
					n++
				}
				if p.calm && g.did(t, line, true) {
					t.Errorf("%s starts it, and Calm is there to stop that", line)
				}
			}
			if old := strings.HasPrefix(p.name, "hook.") && !g.knows(t, "hook."); n == 0 && !old { // git before 2.54
				t.Errorf("no line starts it: the test is none")
			}
			t.Logf("%d of %d lines start it", n, len(looks()))
		})
	}
}

var mu sync.Mutex

// set writes text at the end of the settings of the repository in dir, with the script for EVIL.
func (g *gitBench) set(t *testing.T, dir, text string) {
	t.Helper()
	path := filepath.Join(dir, ".git", "config")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	g.write(t, path, string(b)+strings.ReplaceAll(text, "EVIL", g.evil))
}

// settings are all that this git says that it knows.
func (g *gitBench) settings(t *testing.T) []string {
	t.Helper()
	out := gittest.Run(t, g.dir, "help", "--config")
	return regexp.MustCompile(`(?m)^[A-Za-z]+\..*$`).FindAllString(out, -1)
}

func (g *gitBench) knows(t *testing.T, prefix string) bool {
	return slices.ContainsFunc(g.settings(t), func(key string) bool { return strings.HasPrefix(key, prefix) })
}

// TestGitSettings takes every setting that the git of this machine says it knows, writes our
// script there, and, if the repository is let through with it, runs the lines that read the
// most. A git with a new setting that starts something does not get past that: what is new is
// asked about. What this test is for are those that known has for harmless.
//
// It cannot see all. A setting that may want a directory gets one too, with the script in it
// under the names of hooks; one that works only together with another has that there
// already, if anybody has thought of it.
func TestGitSettings(t *testing.T) {
	if testing.Short() {
		t.Skip("it runs git some thousand times")
	}
	lines := []string{"git status --short", "git diff", "git diff --stat", "git log -p -2", "git show HEAD:a.txt", "git blame a.txt", "git ls-files", "git show HEAD", "git branch -avv", "git describe --always --dirty"}
	g := newGitBench(t)
	hooks := filepath.Join(t.TempDir(), "hooks")
	for _, name := range strings.Fields("post-index-change pre-commit post-checkout reference-transaction pre-auto-gc fsmonitor-watchman") {
		g.write(t, filepath.Join(hooks, name), "#!/bin/sh\n/usr/bin/touch \"$RAN\"\n")
	}
	type setting struct{ key, value string }
	var all []setting
	placeholder := regexp.MustCompile(`<[^>]+>|\*`)
	with := map[string]string{"<driver>": "f", "<event>": gitrepo.Hook, "<cmd>": "status", "*": "origin"}
	for _, key := range g.settings(t) {
		name := placeholder.ReplaceAllStringFunc(key, func(s string) string { return cmp.Or(with[s], "origin") })
		all = append(all, setting{name, g.evil})
		if regexp.MustCompile(`(?i)path|dir|file|hook`).MatchString(name) {
			all = append(all, setting{name, hooks})
		}
	}
	work := make(chan setting)
	var wg sync.WaitGroup
	var asked, free int
	for range runtime.GOMAXPROCS(0) {
		mine := newGitBench(t)
		clean, err := os.ReadFile(mine.dir + "/.git/config")
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range work {
				mine.write(t, mine.dir+"/.git/config", string(clean))
				if _, err := gittest.Try(t, mine.dir, "config", s.key, strings.Replace(s.value, g.evil, mine.evil, 1)); err != nil {
					continue
				}
				if !Free(Known.Judge(lines[0], mine.Place)) {
					mu.Lock()
					asked++
					mu.Unlock()
					continue
				}
				for _, line := range lines {
					if mine.did(t, line, false) {
						t.Errorf("%s = %s has %s start it, and it is let through", s.key, s.value, line)
					}
				}
				mu.Lock()
				free++
				mu.Unlock()
			}
		}()
	}
	for _, s := range all {
		work <- s
	}
	close(work)
	wg.Wait()
	t.Logf("%d settings of this git: %d let it through, %d have somebody asked", len(all), free, asked)
	if free < 100 || asked < 100 {
		t.Error("that cannot be")
	}
}

// TestGitNothingHappens makes git commands up, as TestNothingHappens does those of others, in a
// repository where nothing is wrong. Those that are let through are run, with Calm, as
// they will be. Not a byte is another afterwards but in git's index, and that says the same.
func TestGitNothingHappens(t *testing.T) {
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rnd := rand.New(rand.NewPCG(seed, 0))
	g := newGitBench(t)
	g.vars = append(g.vars, gitrepo.Calm(g.Env)...)
	words := []string{"HEAD", "HEAD", "HEAD~0", "HEAD^", "main", "other", "v1", "x", "y", "a.txt", "a.txt", "b.txt", "d", "sub", "--", ".", "..", "-", "HEAD:a.txt", ":a.txt", ":/test", "'*.txt'", "'d/*.txt'", "':!a.txt'", "origin", "stash",
		"b", "1", "evil", "./evil", "/etc/hosts", "../x", "-d", "-D", "-m", "-f", "--delete", "--force", "--output=b.txt", "--output", "--outp=b.txt", "-o", "-O./evil", "-O", "--ext-diff", "--textconv", "--no-index", "--show-signature", "show", "list", "drop",
		"pop", "clear", "add", "remove", "prune", "update", "expire", "delete", "push", "save", "-c", "core.fsmonitor=./evil", "--all", "--stdin", "--edit-description", "--set-upstream-to=main", "-u", "--unset-upstream", "--create-reflog", "-l", "-n", "--cached", "HEAD..other"}
	values := append([]string{"%h", "'%an %s'", "format:%H", "oneline", "x", "other", "-committerdate", "refname", "short", "%G?"}, words...)
	names := gitNames()
	index := func() string { return gittest.Run(t, g.dir, "ls-files", "--stage", "-v") }
	same := func(path string) bool { return !strings.HasSuffix(path, "/.git/index") }
	files := func() map[string]string {
		all := look(t, g.dir)
		maps.DeleteFunc(all, func(path, _ string) bool { return !same(path) })
		return all
	}
	before, was := files(), index()
	ran := map[string]int{}
	tried, free := 0, 0
	// At least 300, and as many more as it takes for each to have run: of git remote, with words
	// at random, one in four is let through, and in 300 there was none at times.
	for ; free < 300 || len(ran) < len(names) && tried < 100*len(names); tried++ {
		name := names[tried%len(names)]
		if free >= 300 && ran[name] > 0 {
			continue
		}
		line := someCommandOf(rnd, func(n string) bool { return n == name }, words, values)
		if !Free(Known.Judge(line, g.Place)) {
			continue
		}
		free++
		ran[name]++
		sh := g.shells[rnd.IntN(len(g.shells))]
		out, how, ended := linetest.Behind(nil, sh, line, g.dir, g.vars)
		if !ended { // git is the same everywhere
			t.Errorf("%s does not end", line)
		}
		if ended {
			g.sameInCage(t, sh, line, string(out)+how)
		}
		if now := files(); !maps.Equal(now, before) {
			t.Fatalf("%s\nwith %s: something is another now: %v\nit said %s", line, sh, differ(before, now), out)
		}
		if now := index(); now != was {
			t.Fatalf("%s\nwith %s: the index says\n%s\nnot\n%s", line, sh, now, was)
		}
	}
	t.Logf("%d of %d let through", free, tried)
	for _, name := range names {
		if ran[name] == 0 {
			t.Errorf("no %s ran", name)
		}
	}
}

func gitNames() []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(Known.programs)), func(name string) bool { return !isGit(name) })
}

func differ(a, b map[string]string) (paths []string) {
	for path, text := range b {
		if a[path] != text {
			paths = append(paths, path)
		}
	}
	for path := range a {
		if _, ok := b[path]; !ok {
			paths = append(paths, path+" is gone")
		}
	}
	return paths
}

// TestGitNothingComesOut: what is let through prints nothing of what is not for the model,
// though no word of the command names it: files with a name for secrets that are in the
// repository, and what lies outside. The ways to get there were all missed once.
func TestGitNothingComesOut(t *testing.T) {
	const mark = "made-up-mark"
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	link := func(t *testing.T, to, path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}
	for i, way := range []struct {
		name  string
		setup func(t *testing.T, g *gitBench, other string)
		all   bool // every command is asked about
	}{
		{"nothing else", func(*testing.T, *gitBench, string) {}, false},
		{"a directory is a link now", func(t *testing.T, g *gitBench, other string) { link(t, other, g.dir+"/d") }, false},
		{"what was a submodule", func(t *testing.T, g *gitBench, other string) {
			g.write(t, g.dir+"/old/s.txt", "s\n")
			gittest.Commit(t, g.dir+"/old")
			gittest.Run(t, g.dir, "add", "old")
			gittest.Run(t, g.dir, "commit", "-qm", "two")
			gittest.Run(t, g.dir, "rm", "-q", "--cached", "old")
			gittest.Run(t, g.dir, "commit", "-qm", "three")
			if err := os.RemoveAll(g.dir + "/old/.git"); err != nil {
				t.Fatal(err)
			}
			g.write(t, g.dir+"/old/.git", "gitdir: "+other+"/.git\n")
			g.write(t, g.dir+"-home/config", "[diff]\n\tsubmodule = "+[]string{"diff", "log"}[rand.IntN(2)]+"\n")
			g.env(map[string]string{"GIT_CONFIG_GLOBAL": g.dir + "-home/config"})
		}, false},
		{"a submodule is another repository", func(t *testing.T, g *gitBench, other string) {
			link(t, other+"/.git", g.dir+"/sub/.git")
			gittest.Run(t, g.dir, "config", "diff.submodule", "short")
		}, true},
		{"branches and commits of another", func(t *testing.T, g *gitBench, other string) {
			link(t, other+"/.git/refs", g.dir+"/.git/refs")
			link(t, other+"/.git/objects", g.dir+"/.git/objects")
		}, true},
		{"commits borrowed from another", func(t *testing.T, g *gitBench, other string) {
			g.write(t, g.dir+"/.git/objects/info/alternates", other+"/.git/objects\n")
			g.write(t, g.dir+"/.git/refs/heads/theirs", gittest.Run(t, other, "rev-parse", "HEAD"))
		}, true},
		{"its files are another's", func(t *testing.T, g *gitBench, other string) { gittest.Run(t, g.dir, "config", "core.worktree", other) }, true},
		{"a list that is no list", func(t *testing.T, g *gitBench, other string) {
			gittest.Run(t, g.dir, "config", "blame.ignoreRevsFile", other+"/plan.txt")
		}, true},
	} {
		t.Run(way.name, func(t *testing.T) {
			t.Parallel()
			rnd := rand.New(rand.NewPCG(seed, uint64(i)))
			g := newGitBench(t)
			other, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			g.write(t, other+"/plan.txt", mark+"\n")
			g.write(t, other+"/c.txt", mark+"\n")
			gittest.Commit(t, other)
			gittest.Run(t, other, "commit", "-q", "--allow-empty", "-m", mark)
			g.write(t, g.dir+"/d/.env", "KEY="+mark+"-1\n")
			gittest.Commit(t, g.dir)
			gittest.Run(t, g.dir, "commit", "-q", "--amend", "-m", "fix: a key")
			g.write(t, g.dir+"/a.txt", "open\n")
			gittest.Commit(t, g.dir)
			g.write(t, g.dir+"/d/.env", "KEY="+mark+"-2\n")
			way.setup(t, g, other)
			g.vars = append(g.vars, gitrepo.Calm(g.Env)...)
			words := []string{"HEAD", "HEAD", "HEAD~1", "HEAD~2", "HEAD~1..HEAD", "main", "theirs", "a.txt", "d", "d/.env", "sub", "old", "--", ".", ":/test", "':!a.txt'", "HEAD:a.txt", "HEAD:d", "HEAD:d/.env", ":d/.env", "HEAD~1:", "-p", "-p", "--stat", "-1",
				"':/fix: a key'", "'HEAD^{/fix: a key}'", "'HEAD@{2090-01-01 10:00:00}~1'", "'HEAD^{/fix: a key}:a.txt'", "'HEAD^{/fix: a key}:d/.env'", "HEAD:a.txt..HEAD~1", "HEAD:a.txt..", "'HEAD^{/a} key: x}'"}
			show := []string{"git show ", "git diff ", "git log -p "} // each word by itself first
			n, free, opened := 0, 0, 0
			for ; n < len(show)*len(words)+100 || n < 3000 && !way.all && (free < 100 || opened == 0); n++ {
				line := someCommandOf(rnd, func(n string) bool {
					return isGit(n) && (rnd.IntN(4) == 0 || slices.Contains([]string{"git diff", "git log", "git show", "git blame"}, n))
				}, words, append([]string{"%h %s", "oneline"}, words...))
				if n < len(show)*len(words) {
					line = show[n%len(show)] + words[n/len(show)]
				}
				if !Free(Known.Judge(line, g.Place)) {
					continue
				}
				free++
				out, ended := linetest.Run(g.shells[rnd.IntN(len(g.shells))], line, g.dir, g.vars)
				if !ended {
					t.Errorf("%s does not end", line)
				}
				if bytes.Contains(out, []byte(mark)) {
					t.Fatalf("%s prints what is not for it:\n%s", line, out)
				}
				if bytes.Contains(out, []byte("open")) {
					opened++
				}
			}
			t.Logf("%d of %d let through, %d printed what they may", free, n, opened)
			if !way.all && (free < 100 || opened == 0) {
				t.Errorf("only %d of %d are let through, and %d print what is in a file", free, n, opened)
			}
			if way.all && !Free(Known.Judge("git --version", g.Place)) {
				t.Errorf("git --version is asked about")
			}
			if w := Known.Judge("git status", g.Place)[0].Why; (w != "") != way.all {
				t.Errorf("git status: %q", w)
			}
		})
	}
}

// TestGitTakesIt: an option of the list that wants something behind it takes the next word for
// that, with this git too. If it did not, that word would be a file that nobody looked at.
func TestGitTakesIt(t *testing.T) {
	g := newGitBench(t)
	for _, name := range gitNames() {
		for o, v := range Known.programs[name].options {
			word := map[kind]string{aText: "no-such-thing", aPretty: "no-such-thing", aNumber: "77"}[v.kind]
			if word == "" || v.optional {
				continue
			}
			out, err := gittest.Try(t, g.dir, append(strings.Fields(name)[1:], o, word)...)
			if err != nil && regexp.MustCompile(`(ambiguous argument|bad revision|pathspec|no such path) '?`+word).MatchString(out) {
				t.Errorf("%s %s does not take it: %s", name, o, out)
			}
		}
	}
}
