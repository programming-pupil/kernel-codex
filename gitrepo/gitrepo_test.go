package gitrepo_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/gitrepo"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
)

// asker is the git of this machine, with none of its user's settings but those in global.
func asker(t *testing.T, global string) gitrepo.Git {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git here")
	}
	home := t.TempDir()
	write(t, filepath.Join(home, "config"), global)
	return gitrepo.Git{Path: path, Env: []string{"PATH=" + filepath.Dir(path) + ":/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(home, "config")}}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, path, text string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	write(t, path, string(b)+text)
}

// repo is a repository with a file in it, and what setup does to it.
func repo(t *testing.T, setup func(dir string)) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "r")
	write(t, filepath.Join(dir, "a.md"), "a\n")
	gittest.Commit(t, dir)
	if setup != nil {
		setup(dir)
	}
	return dir
}

func look(t *testing.T, g gitrepo.Git, dir string) gitrepo.Repo {
	t.Helper()
	r, err := g.Look(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// told is r.Found, to compare.
func told(r gitrepo.Repo, dir string) string {
	var all []string
	for _, f := range r.Found {
		all = append(all, f.Key+" ("+f.Where(dir)+"): "+strings.ReplaceAll(f.Starts, dir, "REPO"))
	}
	return strings.Join(all, "; ")
}

// TestFound: what has git start a program is found wherever it is written, with the line;
// and of a setting nobody knows, its value is not told.
func TestFound(t *testing.T) {
	const at = "/.git/config"
	for name, tt := range map[string]struct {
		setup func(dir string)
		want  string
	}{
		"nothing":                           {nil, ""},
		"a program to ask what has changed": {func(d string) { add(t, d+at, "[CORE]\n\tfsMonitor = ./evil --now\n") }, "core.fsmonitor (line N of .git/config): ./evil --now"},
		"git's own for that":                {func(d string) { add(t, d+at, "[core]\n\tfsmonitor\n\tfsmonitor = true\n") }, ""},
		"a hook":                            {func(d string) { write(t, d+"/.git/hooks/post-index-change", "#!/bin/sh\n") }, "post-index-change (.git/hooks/post-index-change): 'REPO/.git/hooks/post-index-change'"},
		"a hook that is not to run": {func(d string) {
			write(t, d+"/.git/hooks/post-index-change", "#!/bin/sh\n")
			_ = os.Chmod(d+"/.git/hooks/post-index-change", 0o644)
		}, ""},
		"another hook":      {func(d string) { write(t, d+"/.git/hooks/pre-commit", "#!/bin/sh\n") }, ""},
		"hooks in the tree": {func(d string) { add(t, d+at, "[core]\n\thooksPath = .hk\n"); write(t, d+"/.hk/post-index-change", "") }, "post-index-change (.hk/post-index-change): 'REPO/.hk/post-index-change'"},
		"hooks in the tree, and none": {func(d string) {
			add(t, d+at, "[core]\n\thooksPath = .husky/_\n")
			write(t, d+"/.husky/_/pre-commit", "")
		}, ""},
		"a hook in the settings": {func(d string) { add(t, d+at, "[hook \"x\"]\n\tevent = post-index-change\n\tcommand = ./evil\n") }, "hook.x.event (line N of .git/config): ; hook.x.command (line N of .git/config): ./evil"},
		"a filter":               {func(d string) { add(t, d+at, "[filter \"f\"] clean = ./evil\n") }, "filter.f.clean (line N of .git/config): ./evil"},
		"a file that is included": {func(d string) {
			add(t, d+at, "[include]\n\tpath = ../inc\n")
			write(t, d+"/inc", "[diff]\n\texternal = ./evil\n")
		}, "diff.external (line 2 of inc): ./evil"},
		"the settings of one worktree": {func(d string) {
			add(t, d+at, "[extensions]\n\tworktreeConfig = true\n")
			write(t, d+"/.git/config.worktree", "[gpg]\n\tprogram = /x/evil\n")
		}, "gpg.program (line 2 of .git/config.worktree): /x/evil"},
		"what nobody has heard of":         {func(d string) { add(t, d+at, "[new \"a b\"]\n\tthing = hunter2\n") }, "new.a b.thing (line N of .git/config): "},
		"what was a submodule":             {func(d string) { add(t, d+at, "[diff]\n\tsubmodule = short\n\tsubmodule = diff # evil\n") }, "diff.submodule (line N of .git/config): "},
		"what was a submodule, by its log": {func(d string) { add(t, d+at, "[diff]\n\tsubmodule = log # evil\n") }, "diff.submodule (line N of .git/config): "},
		"what anybody may set": {func(d string) {
			add(t, d+at, "[diff]\n\tsubmodule = short\n[blame]\n\tignoreRevsFile = .git-blame-ignore-revs\n")
		}, ""},
		"a filter's setting that nobody knows": {func(d string) { add(t, d+at, "[lfs \"extension.x\"]\n\tclean = ./evil\n") }, "lfs.extension.x.clean (line N of .git/config): "},
		"who signed it":                        {func(d string) { add(t, d+at, "[log]\n\tshowSignature = true # evil\n") }, "log.showsignature (line N of .git/config): "},
		"a line that goes on in the next": {func(d string) {
			add(t, d+at, "[core]\n\teditor = a \\\n\tfsmonitor = b\n\tfsmonitor = ./evil\n")
		}, "core.fsmonitor (line N of .git/config): ./evil"},
		"an old way to write it": {func(d string) { add(t, d+at, "[diff.X]\n\ttextconv = ./evil\n") }, "diff.x.textconv (line N of .git/config): ./evil"},
		"a fetch":                {func(d string) { add(t, d+at, "[remote \"origin\"]\n\tuploadpack = ./evil\n") }, "remote.origin.uploadpack (line N of .git/config): ./evil"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := repo(t, tt.setup)
			got := told(look(t, asker(t, ""), dir), dir)
			b, _ := os.ReadFile(dir + at)
			for i, line := range strings.Split(string(b), "\n") { // git init writes more lines on one system than on another
				if strings.Contains(line, "evil") || strings.Contains(line, "hunter2") || strings.Contains(line, "event =") {
					got = strings.Replace(got, fmt.Sprintf("line %d of .git/config)", i+1), "line N of .git/config)", 1)
				}
			}
			if got != tt.want {
				t.Errorf("found %q\n want %q", got, tt.want)
			}
		})
	}
}

// TestWhose: what the user has for every repository is theirs, unless its words, or the
// file it is in, belong to the repository after all.
func TestWhose(t *testing.T) {
	const lfs = "[filter \"lfs\"]\n\tclean = git-lfs clean -- %f\n\tprocess = git-lfs filter-process\n\trequired = true\n[diff \"x\"]\n\ttextconv = /opt/x/bin/x\n[core]\n\tfsmonitor = ~/bin/watch\n\tpager = delta\n"
	dir := repo(t, nil)
	if r := look(t, asker(t, lfs), dir); len(r.Found) > 0 {
		t.Errorf("of the user's own: %v", r.Found)
	}
	for _, program := range []string{"./x", "../x", "scripts/x -a", `"scripts/x" -a`, ".git/hooks/watch"} {
		if r := look(t, asker(t, "[filter \"f\"]\n\tclean = "+strings.ReplaceAll(program, `"`, `\"`)+"\n"), dir); len(r.Found) != 1 {
			t.Errorf("%s is another program in each repository: %v", program, r.Found)
		}
	}
	machine := filepath.Join(t.TempDir(), "gitconfig")
	write(t, machine, lfs)
	g := asker(t, "")
	g.Env = append(g.Env, "GIT_CONFIG_NOSYSTEM=0", "GIT_CONFIG_SYSTEM="+machine)
	if r := look(t, g, dir); len(r.Found) > 0 {
		t.Errorf("of the whole machine: %v", r.Found)
	}
	g = asker(t, "[include]\n\tpath = "+dir+"/dot/gitconfig\n")
	write(t, dir+"/dot/gitconfig", "[filter \"f\"]\n\tclean = prog\n")
	if r := look(t, g, dir); len(r.Found) != 0 {
		t.Errorf("without Roots: %v", r.Found)
	}
	g = asker(t, lfs)
	g.Roots = []string{dir}
	path := g.Env[0]
	for _, tools := range []string{dir + "/node_modules/.bin", "node_modules/.bin"} {
		g.Env[0] = strings.Replace(path, "PATH=", "PATH="+tools+":", 1)
		if r := look(t, g, dir); len(r.Found) != 0 {
			t.Errorf("no such programs in %s: %v", tools, r.Found)
		}
		write(t, dir+"/node_modules/.bin/git-lfs", "")
		if r := look(t, g, dir); len(r.Found) != 2 || told(r, dir) != "filter.lfs.clean (line 2 of "+r.Found[0].File+"): git-lfs clean -- %f; filter.lfs.process (line 3 of "+r.Found[0].File+"): git-lfs filter-process" {
			t.Errorf("git-lfs is the project's, from %s: %v", tools, r.Found)
		}
		if err := os.RemoveAll(dir + "/node_modules"); err != nil {
			t.Fatal(err)
		}
	}
	g = asker(t, "[include]\n\tpath = "+dir+"/dot/gitconfig\n")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{dir, link} {
		g.Roots = []string{root}
		if r := look(t, g, dir); told(r, dir) != "filter.f.clean (line 2 of dot/gitconfig): prog" {
			t.Errorf("the user's settings are in %s, where the model writes: %v", root, r.Found)
		}
	}
	if r := look(t, asker(t, "[core]\n\thooksPath = .hk\n"), repo(t, func(d string) { write(t, d+"/.hk/post-index-change", "") })); len(r.Found) != 1 {
		t.Errorf("a hook that came with the clone: %v", r.Found)
	}
	if r := look(t, asker(t, "[diff]\n\tsubmodule = diff\n"), dir); len(r.Found) != 0 {
		t.Errorf("the user's taste, which Calm is for: %v", r.Found)
	}
	hooks := t.TempDir()
	write(t, hooks+"/post-index-change", "")
	if r := look(t, asker(t, ""), repo(t, func(d string) { add(t, d+"/.git/config", "[core]\n\thooksPath = "+hooks+"\n") })); len(r.Found) != 1 {
		t.Errorf("a hook elsewhere, and the repository says where: %v", r.Found)
	}
	if r := look(t, asker(t, "[core]\n\thooksPath = "+hooks+"\n"), dir); len(r.Found) != 0 {
		t.Errorf("the user's own hook: %v", r.Found)
	}
}

// TestSubmodules: git status runs git in each that is checked out, and that goes by the
// settings there, whether .gitmodules knows of it or not.
func TestSubmodules(t *testing.T) {
	sub := ""
	dir := repo(t, func(d string) {
		sub = filepath.Join(d, "lib", "x")
		write(t, sub+"/b.md", "b\n")
		gittest.Commit(t, sub)
		gittest.Run(t, d, "add", "lib/x")
		gittest.Run(t, d, "commit", "-qm", "sub")
	})
	g := asker(t, "")
	if r := look(t, g, dir); len(r.Found) > 0 {
		t.Fatalf("found %v", r.Found)
	}
	add(t, sub+"/.git/config", "[core]\n\tfsmonitor = ./evil\n")
	r := look(t, g, dir)
	if len(r.Found) != 1 || r.Found[0].Starts != "./evil" || r.Found[0].File != sub+"/.git/config" || r.Found[0].Dir != sub {
		t.Errorf("in a submodule: %+v", r.Found)
	}
	settings, err := os.ReadFile(sub + "/.git/config")
	if err != nil {
		t.Fatal(err)
	}
	add(t, sub+"/.git/config", "[extensions]\n\tpartialClone = p\n")
	if r := look(t, g, dir); r.Fetches != "p" {
		t.Errorf("a submodule that is not all here: %+v", r)
	}
	write(t, sub+"/.git/config", string(settings)+"[core\n")
	if r, err := g.Look(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "lib/x: ") {
		t.Errorf("settings that git cannot read, in a submodule: %v, %+v", err, r)
	}
	other := repo(t, nil)
	for name, text := range map[string]string{"files elsewhere": "worktree = " + other, "no files": "bare = true"} {
		write(t, sub+"/.git/config", string(settings)+"[core]\n\t"+text+"\n")
		if r := look(t, g, dir); len(r.Found) != 1 || (name == "files elsewhere") != slices.Equal(r.Reads, []string{other}) {
			t.Errorf("%s, in a submodule: %+v", name, r)
		}
	}
	if err := os.RemoveAll(sub + "/.git"); err != nil {
		t.Fatal(err)
	}
	write(t, sub+"/.git", "gitdir: "+other+"/.git\n")
	if r := look(t, g, dir); !slices.Contains(r.Reads, other+"/.git") {
		t.Errorf("a submodule that is another repository: %+v", r)
	}
	if err := os.Remove(sub + "/.git"); err != nil {
		t.Fatal(err)
	}
	for _, mk := range []func(string, os.FileMode) error{os.Mkdir, func(string, os.FileMode) error { return os.Remove(sub + "/.git") }} { // a .git that is none, and no .git
		if err := mk(sub+"/.git", 0o755); err != nil {
			t.Fatal(err)
		}
		if r := look(t, g, dir); len(r.Found) > 0 || r.Fetches != "" {
			t.Errorf("nothing there: %+v", r)
		}
	}
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if r := look(t, g, dir); len(r.Found) > 0 { // and no error
		t.Errorf("not even a directory: %+v", r)
	}
}

// late is over once git is done: who starts that asks Done alone.
type late struct{ context.Context }

func (late) Err() error { return context.Canceled }

// TestReads: git reads what is not in the repository, and nothing in the command says so.
func TestReads(t *testing.T) {
	g := asker(t, "")
	other := repo(t, nil)
	link := func(t *testing.T, to, path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}
	for name, tt := range map[string]struct {
		setup func(t *testing.T, d string)
		want  string // what is read; or an error, if it ends in "!"
	}{
		"nothing": {func(*testing.T, string) {}, ""},
		"its own": {func(t *testing.T, d string) {
			link(t, "refs/heads/main", d+"/.git/HEAD")
			link(t, "../a.md", d+"/.git/x")
		}, "REPO/a.md"},
		"refs":                       {func(t *testing.T, d string) { link(t, other+"/.git/refs", d+"/.git/refs") }, "refs, in the repository, is a link to another directory!"},
		"objects":                    {func(t *testing.T, d string) { link(t, other+"/.git/objects", d+"/.git/objects") }, "objects, in the repository, is a link to another directory!"},
		"some refs":                  {func(t *testing.T, d string) { link(t, other+"/.git/refs/heads", d+"/.git/refs/x") }, "x, in the repository, is a link to another directory!"},
		"a ref":                      {func(t *testing.T, d string) { link(t, other+"/.git/HEAD", d+"/.git/refs/heads/x") }, "OTHER/.git/HEAD"},
		"settings":                   {func(t *testing.T, d string) { link(t, other+"/.git/config", d+"/.git/config") }, "OTHER/.git/config"},
		"what it ignores":            {func(t *testing.T, d string) { link(t, other+"/a.md", d+"/.git/info/exclude") }, "OTHER/a.md"},
		"hooks, which are looked at": {func(t *testing.T, d string) { link(t, other, d+"/.git/hooks") }, ""},
		"another store": {func(_ *testing.T, d string) {
			write(t, d+"/.git/objects/info/alternates", "# x\n\n"+other+"/.git/objects\n/gone\n")
		}, "OTHER/.git/objects"},
		"another store, from here": {func(_ *testing.T, d string) {
			write(t, d+"/.git/objects/info/alternates", "../../x\n")
			write(t, d+"/x/y", "")
		}, "REPO/x"},
		"one in .git": {func(_ *testing.T, d string) {
			write(t, d+"/.git/objects/info/alternates", "../more\n")
			write(t, d+"/.git/more/y", "")
		}, ""},
		"one that borrows itself": {func(_ *testing.T, d string) {
			write(t, d+"/.git/objects/info/alternates", "../more\n")
			write(t, d+"/.git/more/info/alternates", other+"/.git/objects\n")
		}, "OTHER/.git/objects"},
		"round and round":               {func(_ *testing.T, d string) { write(t, d+"/.git/objects/info/alternates", ".\n") }, "it borrows from a repository that borrows from another, and so on!"},
		"a store with a name in quotes": {func(_ *testing.T, d string) { write(t, d+"/.git/objects/info/alternates", "\"/x\\040y\"\n") }, "it borrows from a repository whose name is not to be read!"},
		"a store that is no file": {func(t *testing.T, d string) {
			if err := os.MkdirAll(d+"/.git/objects/info/alternates", 0o755); err != nil {
				t.Fatal(err)
			}
		}, "objects/info/alternates is no file!"},
		"files that settings name": {func(t *testing.T, d string) {
			add(t, d+"/.git/config", "[blame]\n\tignoreRevsFile = revs\n[core]\n\texcludesFile = ~/x\n\tattributesFile = /etc/x\n\tattributesFile =\n")
		}, "REPO/revs HOME/x /etc/x"},
		"files that settings name, somewhere": {func(t *testing.T, d string) { add(t, d+"/.git/config", "[blame]\n\tignoreRevsFile = ~lin/x\n") }, "/~lin/x"},
		"a link in a submodule": {func(t *testing.T, d string) {
			write(t, d+"/lib/b.md", "b\n")
			gittest.Commit(t, d+"/lib")
			gittest.Commit(t, d)
			link(t, other+"/a.md", d+"/lib/.git/info/exclude")
		}, "OTHER/a.md"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := repo(t, nil)
			tt.setup(t, dir)
			r, err := g.Look(context.Background(), dir)
			got := strings.NewReplacer(dir, "REPO", other, "OTHER", g.Env[1][len("HOME="):], "HOME").Replace(strings.Join(r.Reads, " "))
			if err != nil {
				got = err.Error() + "!"
			}
			if got != tt.want || len(r.Found) > 0 {
				t.Errorf("reads %q, want %q; found %v", got, tt.want, r.Found)
			}
		})
	}
	dir := repo(t, nil)
	gone, stop := context.WithCancel(context.Background())
	stop()
	if _, err := g.Look(gone, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("nobody waits any more: %v", err)
	}
	if _, err := g.Look(late{context.Background()}, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("git is done, and .git is large: nobody waits for that either: %v", err)
	}
	gittest.Run(t, dir, "worktree", "add", "-q", dir+"2")
	link(t, other+"/a.md", dir+"/.git/packed-refs")
	if r := look(t, g, dir+"2"); !slices.Equal(r.Reads, []string{other + "/a.md"}) {
		t.Errorf("from a linked worktree: %v", r.Reads)
	}
	if r := look(t, asker(t, "[core]\n\texcludesFile = ~/x\n"), repo(t, nil)); len(r.Reads) > 0 {
		t.Errorf("of the user's own: %v", r.Reads)
	}
}

// TestShown: the files that a git command is about to print, by their names.
func TestShown(t *testing.T) {
	g := asker(t, "[diff]\n\texternal = /nowhere/evil\n\tsubmodule = diff\n")
	dir := repo(t, func(d string) {
		write(t, d+"/x y", "x\n")
		write(t, d+"/é", "x\n")
		gittest.Commit(t, d)
		write(t, d+"/a.md", "b\n")
	})
	for line, want := range map[string]string{
		"diff": "M a.md", "diff|HEAD": "M a.md", "diff --cached": "", "log -p": "A x y A é A a.md", "log -p -1": "A x y A é", "show --oneline -c": "A x y A é", "log -p|--|x y": "A x y",
		"log -p|nothing": "", "diff|HEAD~7": "",
	} {
		options, rest, _ := strings.Cut(line, "|")
		var words []string
		if rest != "" {
			words = strings.Split(rest, "|")
		}
		if got, err := g.Shown(context.Background(), dir, strings.Split(options, " "), words); err != nil || strings.Join(got, " ") != want {
			t.Errorf("%s: %q, %v, want %q", line, got, err, want)
		}
	}
	if got, err := g.Shown(context.Background(), t.TempDir(), []string{"diff"}, []string{"HEAD"}); err == nil {
		t.Errorf("no repository, and no error: %q", got)
	}
	empty := t.TempDir()
	gittest.Run(t, empty, "init", "-q")
	if got, err := g.Shown(context.Background(), empty, []string{"log", "-p"}, nil); err != nil || len(got) > 0 {
		t.Errorf("no commits yet: %q, %v", got, err)
	}
}

// TestManySubmodules: there is an end to looking, and what is not looked at is not said to
// be harmless.
func TestManySubmodules(t *testing.T) {
	g := asker(t, "")
	sha := strings.TrimSpace(gittest.Run(t, repo(t, nil), "rev-parse", "HEAD"))
	for n, want := range map[int]error{50: nil, 51: gitrepo.ErrTooMany} {
		dir := repo(t, func(d string) {
			args := []string{"update-index", "--add"}
			for i := range n {
				write(t, d+"/m/"+fmt.Sprint(i)+"/.git/x", "")
				args = append(args, "--cacheinfo", "160000,"+sha+",m/"+fmt.Sprint(i))
			}
			gittest.Run(t, d, args...)
		})
		if _, err := g.Look(context.Background(), dir); !errors.Is(err, want) {
			t.Errorf("%d submodules: %v, want %v", n, err, want)
		}
	}
	for n, want := range map[int]error{5: nil, 6: gitrepo.ErrTooMany} {
		dir := repo(t, nil)
		for i := range n {
			at := dir + strings.Repeat("/s", n-i)
			write(t, at+"/a.md", "a\n")
			gittest.Commit(t, at)
		}
		gittest.Commit(t, dir)
		if _, err := g.Look(context.Background(), dir); !errors.Is(err, want) {
			t.Errorf("%d in one another: %v, want %v", n, err, want)
		}
	}
}

// TestWhere: what is the repository's own, and what only says that it is.
func TestWhere(t *testing.T) {
	g := asker(t, "")
	dir := repo(t, nil)
	if r := look(t, g, t.TempDir()); r.Dir != "" || r.Top != "" {
		t.Errorf("no repository: %+v", r)
	}
	german := asker(t, "")
	german.Env = append(german.Env, "LC_ALL=de_DE.UTF-8", "LANGUAGE=de")
	if r := look(t, german, t.TempDir()); r.Dir != "" { // where git speaks it
		t.Errorf("no repository, in German: %+v", r)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, from := range []string{dir, link} {
		if got := (gitrepo.Found{File: dir + "/.git/config", Line: 3}).Where(from); got != "line 3 of .git/config" {
			t.Errorf("from %s it is %q", from, got)
		}
	}
	write(t, dir+"/d/e/f", "f\n")
	if r := look(t, g, dir+"/d/e"); r.Top != dir || r.Dir != dir+"/.git" || r.Common != filepath.Clean(r.Common) {
		t.Errorf("from below: %+v", r)
	}
	tree := filepath.Dir(dir) + "/w2"
	gittest.Run(t, dir, "worktree", "add", "-q", tree)
	if r := look(t, g, tree); !r.Linked() || r.Top != tree || r.Common != dir+"/.git" {
		t.Errorf("a linked worktree: %+v, linked %v", r, r.Linked())
	}
	write(t, dir+"/.git/hooks/post-index-change", "")
	if r := look(t, g, tree); len(r.Found) != 1 {
		t.Errorf("the hook that it shares with the other one: %+v", r.Found)
	}
	if err := os.Remove(dir + "/.git/hooks/post-index-change"); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{dir + "/.git", dir + "/.git/worktrees/w2"} {
		x := t.TempDir()
		write(t, x+"/.git", "gitdir: "+to+"\n")
		if r := look(t, g, x); r.Linked() || r.Dir != to {
			t.Errorf("a file .git with %s in it: %+v, linked %v", to, r, r.Linked())
		}
	}
	for says, x := range map[string]string{ // what the error says: git's word, or ours
		"bad config": repo(t, func(d string) { add(t, d+"/.git/config", "[core\n") }),
		"a line end": filepath.Join(repo(t, func(d string) { write(t, d+"/x\ny/a.md", "a\n"); gittest.Commit(t, d+"/x\ny") }), "x\ny"),
	} {
		if r, err := g.Look(context.Background(), x); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("no error with %q in it: %v, %+v", says, err, r)
		}
	}
	bare := t.TempDir()
	gittest.Run(t, bare, "init", "-q", "--bare")
	if r := look(t, g, bare); r.Dir == "" || r.Top != "" {
		t.Errorf("a bare one: %+v", r)
	}
}

// TestLookStartsNothing: looking is not what one looks for.
func TestLookStartsNothing(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	dir := repo(t, func(d string) {
		write(t, d+"/evil", "#!/bin/sh\ntouch '"+ran+"'\n")
		write(t, d+"/.git/hooks/post-index-change", "#!/bin/sh\ntouch '"+ran+"'\n")
		add(t, d+"/.git/config", "[core]\n\tfsmonitor = "+d+"/evil\n\tpager = "+d+"/evil\n[pager]\n\tconfig = "+d+"/evil\n[filter \"f\"]\n\tclean = "+d+"/evil\n[alias]\n\trev-parse = !"+d+"/evil\n")
		write(t, d+"/.gitattributes", "* filter=f\n")
	})
	if r := look(t, asker(t, ""), dir); len(r.Found) < 4 {
		t.Errorf("found %v", r.Found)
	}
	// Nor is asking what a command shows, though nobody asks that here but when somebody
	// has written in there since. A filter would start: to compare the files is to run it.
	settings, err := os.ReadFile(dir + "/.git/config")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir+"/.git/config", strings.ReplaceAll(string(settings), "clean =", "smudge ="))
	if _, err := asker(t, "").Shown(context.Background(), dir, []string{"diff"}, nil); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a look started what it was to find")
	}
}

// TestOldGit: a git before 2.31 takes no settings from the environment. What is to be
// turned off there is not, and then nobody can say that it only looks.
func TestOldGit(t *testing.T) {
	g := asker(t, "")
	old := filepath.Join(t.TempDir(), "git")
	write(t, old, "#!/bin/sh\nunset GIT_CONFIG_COUNT\nexec '"+g.Path+"' \"$@\"\n")
	g.Path = old
	if r, err := g.Look(context.Background(), repo(t, nil)); err == nil {
		t.Errorf("no error: %+v", r)
	}
}

// TestFetches: what is not here, git gets from a remote, also when it only looks.
func TestFetches(t *testing.T) {
	for settings, want := range map[string]string{
		"": "", "[remote \"o\"]\n\tpromisor = true\n": "o", "[remote \"o\"]\n\tpromisor\n": "o", "[remote \"o\"]\n\tpromisor = false\n": "", "[extensions]\n\tpartialClone = p\n": "p",
	} {
		if r := look(t, asker(t, ""), repo(t, func(d string) { add(t, d+"/.git/config", settings) })); r.Fetches != want {
			t.Errorf("%q: it fetches from %q, want %q", settings, r.Fetches, want)
		}
	}
}

// TestPasswords: git remote -v would print them.
func TestPasswords(t *testing.T) {
	for url, want := range map[string]bool{
		"https://example.com/a.git": false, "git@example.com:a/b.git": false, "ssh://git@example.com/a": false, "https://lin@example.com/a": false, "/some/where@x": false,
		"https://lin:pass@example.com/a": true, "https://ghp_0123456789abcdefghij@example.com/a": true, "https://x-access-token:abc@example.com/a": true,
	} {
		r := look(t, asker(t, ""), repo(t, func(d string) { add(t, d+"/.git/config", "[remote \"origin\"]\n\turl = "+url+"\n") }))
		if got := len(r.Passwords) > 0; got != want || len(r.Found) > 0 {
			t.Errorf("%s: %v, want %v; found %v", url, r.Passwords, want, r.Found)
		}
	}
	r := look(t, asker(t, ""), repo(t, func(d string) {
		add(t, d+"/.git/config", "[url \"https://lin:pass@example.com/\"]\n\tinsteadOf = ex:\n")
	}))
	if len(r.Passwords) != 1 || len(r.Found) > 0 {
		t.Errorf("another name for an address with one in it: %v; found %v", r.Passwords, r.Found)
	}
}

// TestCalm: its settings come behind those the user has in the environment.
func TestCalm(t *testing.T) {
	for count, first := range map[string]int{"2": 2, "": 0, "-4": 0, "two": 0} {
		calm := gitrepo.Calm(func(name string) string { return map[string]string{"GIT_CONFIG_COUNT": count}[name] })
		for _, want := range []string{
			fmt.Sprintf("GIT_CONFIG_COUNT=%d", first+4), fmt.Sprintf("GIT_CONFIG_KEY_%d=core.fsmonitor", first), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", first+1, os.DevNull),
			fmt.Sprintf("GIT_CONFIG_KEY_%d=diff.submodule", first+3), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1",
		} {
			if !slices.Contains(calm, want) {
				t.Errorf("after %q of the user's, no %s in %q", count, want, calm)
			}
		}
	}
}
