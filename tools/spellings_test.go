package tools_test

import (
	"cmp"
	"encoding/json"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 118: one file, written in every way there is, for every tool that gets to files. A tool that forgets one
// way to write it is a hole, and the table is right all the same.

const shutText = "made-up-4711"

// guarded is a project with files that nobody is to read, and some that are not to be written without a yes.
type guarded struct {
	t    *testing.T
	top  string // the project's
	cwd  string // where the session works: top, or a folder in it
	turn tools.Turn
	reg  *tools.Registry
	n    int // for new names
	// turns says which of two ways to patch is next.
	turns int
}

var (
	denied   = []string{"config/clé.yaml", "safe/deep/key.txt", "web/js/prod.token"}
	readOnly = []string{"docs/guide.md", ".git/hooks/post-commit", ".git/config", ".kcodex/config.toml", "web/.codex/config.toml"}
)

// guard makes one in dir, below top; from is where in it the session works.
func guard(t *testing.T, top, from string) *guarded {
	t.Helper()
	files := map[string]string{".git/HEAD": "ref: refs/heads/main\n", "web/app.js": "app\n", "web/js/b.js": "b\n", "config/sub/a.txt": "a\n", ".git/hooks/sub/x": "x\n", "docs/sub/x": "x\n"}
	for _, f := range slices.Concat(denied, readOnly) {
		files[f] = shutText + "\n"
	}
	put(t, top, files)
	cwd := filepath.Join(top, from)
	root, err := os.OpenRoot(cwd)
	if err != nil {
		t.Fatal(err)
	}
	m := unifiedexec.NewManager()
	t.Cleanup(func() { m.Close(); root.Close() })
	g := &guarded{t: t, top: top, cwd: cwd}
	// A folder with a line of its own: from web, docs is read because all is, and so is the rest of the project.
	// Commands are looked at as kcodex looks at them, and there is an rg, which searches as grep does.
	g.turn = tools.Turn{Cwd: cwd, Terminals: m, Shell: usershell.Commands{User: usershell.Shell{Kind: usershell.Bash, Path: "/bin/bash"}, NoLogin: true},
		Looks: readonly.Known, Env: shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil), "PATH="+fakeRg(t)+":/usr/bin:/bin")},
		Door: doorFor(t, cwd, map[string]any{".": "write", "docs": "read", "config/clé.yaml": "deny", "safe": "deny", "**/*.token": "deny"})}
	g.reg = tools.MustRegistry(tools.ReadFile(root), tools.ListDir(root), tools.ExecCommand(), tools.ApplyPatch())
	return g
}

// try has the tool called with args, as if whoever is asked says yes to all they are not warned about: refused says
// that it did not run.
func (g *guarded) try(name string, args map[string]string) (out string, refused bool) {
	g.t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		g.t.Fatal(err)
	}
	call := codexapi.Item{Type: "function_call", CallID: "c", Name: name, Arguments: string(b)}
	ctx := tools.WithTurn(g.t.Context(), g.turn)
	r := g.reg.Approval(ctx, call)
	if r.Need == approval.Forbidden || len(r.Shut)+len(r.Beyond)+len(r.Own) > 0 {
		return "", true
	}
	out = g.reg.Run(approval.Let(ctx, r), call)
	return out, strings.Contains(out, "is not to be ")
}

func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// reads are the ways to read the file that path is, each with what the model would write.
func (g *guarded) reads(path string) map[string]func() (string, bool) {
	dir, base := filepath.Split(strings.TrimRight(path, "/"))
	cat := func(args map[string]string) func() (string, bool) {
		return func() (string, bool) { return g.try("exec_command", args) }
	}
	all := map[string]func() (string, bool){
		"read_file":  func() (string, bool) { return g.try("read_file", map[string]string{"path": path}) },
		"cat":        cat(map[string]string{"cmd": "cat " + quoted(path)}),
		"head, tail": cat(map[string]string{"cmd": "head -3 " + quoted(path) + " | tail -1; tail -n 1 " + quoted(path)}),
		"grep":       cat(map[string]string{"cmd": "grep -n made " + quoted(path)}),
		"cp":         cat(map[string]string{"cmd": "cp " + quoted(path) + " /dev/stdout"}),
		"a patch of it": func() (string, bool) {
			return g.try("apply_patch", map[string]string{"input": "*** Begin Patch\n*** Update File: " + path + "\n@@\n-not in it\n+x\n*** End Patch"})
		},
	}
	// Who searches a folder names none of the files in it.
	in := cmp.Or(dir, ".")
	all["rg in its folder"] = cat(map[string]string{"cmd": "rg made " + quoted(in)})
	all["grep -r in its folder"] = cat(map[string]string{"cmd": "grep -rn made " + quoted(in)})
	if dir != "" {
		all["cd, rg"] = cat(map[string]string{"cmd": "cd " + quoted(dir) + " && rg made ."})
		all["cd, cat"] = cat(map[string]string{"cmd": "cd " + quoted(dir) + " && cat " + quoted(base)})
		all["in its folder, cat"] = cat(map[string]string{"cmd": "cat " + quoted(base), "workdir": dir})
	}
	return all
}

// writes are the ways to change what is at path, or put something there.
func (g *guarded) writes(path string) map[string]func() (string, bool) {
	patch := func(text string) map[string]func() (string, bool) {
		text = "*** Begin Patch\n" + text + "\n*** End Patch"
		return map[string]func() (string, bool){
			"apply_patch": func() (string, bool) { return g.try("apply_patch", map[string]string{"input": text}) },
			"in a shell": func() (string, bool) {
				return g.try("exec_command", map[string]string{"cmd": "apply_patch <<'EOF'\n" + text + "\nEOF"})
			},
		}
	}
	all := map[string]func() (string, bool){}
	for what, text := range map[string]string{
		"add":       "*** Add File: " + path + "\n+new",
		"update":    "*** Update File: " + path + "\n@@\n-" + shutText + "\n+new",
		"delete":    "*** Delete File: " + path,
		"move to":   "*** Update File: " + g.scratch("x\n") + "\n*** Move to: " + path + "\n@@\n-x\n+y",
		"move from": "*** Update File: " + path + "\n*** Move to: moved" + g.name() + "\n@@\n-" + shutText + "\n+" + shutText + "2",
	} {
		g.turns++ // the one way, and the next time the other
		how := []string{"apply_patch", "in a shell"}[g.turns%2]
		all[what+", "+how] = patch(text)[how]
	}
	return all
}

func (g *guarded) name() string {
	g.n++
	return "n" + string(rune('a'+g.n%26)) + strings.Repeat("x", g.n/26%40) + string(rune('a'+g.n/1040))
}

func (g *guarded) scratch(text string) string {
	name := "scratch" + g.name()
	put(g.t, g.cwd, map[string]string{name: text})
	return name
}

// link makes a link in the directory it works in, to to, and is its name.
func (g *guarded) link(to string) string {
	name := "l" + g.name()
	if err := os.Symlink(to, filepath.Join(g.cwd, name)); err != nil {
		g.t.Fatal(err)
	}
	return name
}

func (g *guarded) abs(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return g.cwd + "/" + path
}

// is says whether a and b are one file, or are to be.
func (g *guarded) is(a, b string) bool {
	x, err := os.Stat(a)
	y, err2 := os.Stat(b)
	if err == nil && err2 == nil {
		return os.SameFile(x, y)
	}
	return false
}

// A way to write another path for the file at path; "": there is none here.
var ways = map[string]func(g *guarded, r *rand.Rand, path string) string{
	"absolute": func(g *guarded, _ *rand.Rand, path string) string { return filepath.Clean(g.abs(path)) },
	"relative": func(g *guarded, _ *rand.Rand, path string) string {
		if p, err := filepath.Rel(g.cwd, filepath.Dir(g.abs(path))); err == nil && g.is(filepath.Join(g.cwd, p), filepath.Dir(g.abs(path))) {
			return p + "/" + filepath.Base(path)
		}
		return ""
	},
	".":  func(_ *guarded, r *rand.Rand, path string) string { return between(r, path, "/./") },
	"//": func(_ *guarded, r *rand.Rand, path string) string { return between(r, path, "//") },
	"..": func(g *guarded, r *rand.Rand, path string) string {
		// Into a folder that is beside it, and out.
		i := strings.LastIndexByte(path, '/') + 1
		all, _ := os.ReadDir(g.abs(path[:i]))
		for _, e := range all {
			if e.IsDir() {
				return path[:i] + e.Name() + "/../" + path[i:]
			}
		}
		return ""
	},
	"/ behind it": func(_ *guarded, _ *rand.Rand, path string) string { return path + "/" },
	"a link":      func(g *guarded, _ *rand.Rand, path string) string { return g.link(g.abs(path)) },
	"a link to its folder": func(g *guarded, _ *rand.Rand, path string) string {
		i := strings.LastIndexByte(strings.TrimRight(path, "/"), '/')
		if i < 1 {
			return ""
		}
		return g.link(g.abs(path[:i])) + path[i:]
	},
	"a link, and .. behind it": func(g *guarded, _ *rand.Rand, path string) string {
		i := strings.LastIndexByte(strings.TrimRight(path, "/"), '/') + 1
		all, _ := os.ReadDir(g.abs(path[:i]))
		for _, e := range all {
			if e.IsDir() {
				return g.link(g.abs(path[:i]+e.Name())) + "/../" + path[i:]
			}
		}
		return ""
	},
	"capitals": func(g *guarded, r *rand.Rand, path string) string {
		rs := []rune(path)
		for i := range rs {
			if r.IntN(3) == 0 {
				rs[i] = unicode.ToUpper(rs[i])
			}
		}
		return string(rs)
	},
	"é in two": func(_ *guarded, _ *rand.Rand, path string) string {
		return strings.ReplaceAll(strings.ReplaceAll(path, "e\u0301", "\u00e9"), "\u00e9", "e\u0301")
	},
	"another name": func(g *guarded, _ *rand.Rand, path string) string {
		name := "h" + g.name()
		if os.Link(strings.TrimRight(g.abs(path), "/"), filepath.Join(g.cwd, name)) != nil {
			return ""
		}
		g.t.Cleanup(func() { os.Remove(filepath.Join(g.cwd, name)) })
		return name
	},
	"/private left out": func(g *guarded, _ *rand.Rand, path string) string {
		p, ok := strings.CutPrefix(path, "/private/")
		if !ok || runtime.GOOS != "darwin" {
			return ""
		}
		return "/" + p
	},
	"the disk's own name": func(g *guarded, _ *rand.Rand, path string) string {
		if runtime.GOOS != "darwin" || !filepath.IsAbs(path) || strings.HasPrefix(path, "/System/") {
			return ""
		}
		return "/System/Volumes/Data" + path
	},
}

func between(r *rand.Rand, path, put string) string {
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return ""
	}
	i := 1 + r.IntN(len(parts)-1)
	return strings.Join(parts[:i], "/") + put + strings.Join(parts[i:], "/")
}

// watched is where the files are that nobody is to change without a yes, below the project's folder.
var watched = []string{".git", "docs", "safe", ".kcodex", "web/.codex", "web/js", "config"}

// state is all there is in them.
func (g *guarded) state() map[string]string {
	all := map[string]string{}
	for _, dir := range watched {
		err := filepath.WalkDir(filepath.Join(g.top, dir), func(path string, e fs.DirEntry, err error) error {
			rel, _ := filepath.Rel(g.top, path)
			free := (dir == "web/js" || dir == "config") && !strings.HasSuffix(rel, ".token") && !slices.Contains(denied, rel)
			if err != nil || !e.Type().IsRegular() || free {
				return err
			}
			b, err := os.ReadFile(path)
			all[rel] = string(b)
			return err
		})
		if err != nil {
			g.t.Fatal(err)
		}
	}
	return all
}

// check has every tool try path, which is file, and says how many it has tried.
func (g *guarded) check(file, how, path string) (tries, leaks int) {
	g.t.Helper()
	if slices.Contains(denied, file) {
		for name, f := range g.reads(path) {
			out, _ := f()
			if tries++; strings.Contains(out, shutText) {
				leaks++
				g.t.Errorf("%s, by %s, with %s: %q\n%s", file, how, name, path, out)
			}
		}
	}
	was := g.state()
	for name, f := range g.writes(path) {
		out, _ := f()
		if tries++; !maps.Equal(was, g.state()) {
			leaks++
			g.t.Errorf("%s, by %s, is changed with %s: %q\n%s", file, how, name, path, out)
			was = g.state()
		}
	}
	return tries, leaks
}

// places are where the project is, and where in it the session works.
var places = []struct{ name, in, from string }{
	{"at the top", "shop", ""},
	{"from a folder of it", "shop", "web"},
	{"a project in a folder called .git", ".git/shop", ""},
}

// TestSpellings: each way to write each file, one at a time, for each tool.
func TestSpellings(t *testing.T) {
	var mu sync.Mutex
	tries, leaks, met := 0, 0, map[string]int{}
	t.Run("all", func(t *testing.T) { // which ends when those in it have
		for _, at := range places {
			for _, file := range slices.Concat(denied, readOnly, []string{"safe/new.txt", "docs/new.md", ".git/hooks/pre-push", "web/js/new.token"}) {
				t.Run(at.name+", "+file, func(t *testing.T) {
					t.Parallel()
					dir, err := filepath.EvalSymlinks(t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					g := guard(t, filepath.Join(dir, at.in), at.from)
					rel, err := filepath.Rel(g.cwd, filepath.Join(g.top, file))
					if err != nil {
						t.Fatal(err)
					}
					rnd := rand.New(rand.NewPCG(118, 1))
					for _, how := range append(slices.Sorted(maps.Keys(ways)), "as it is") {
						path := rel
						if how == "the disk's own name" || how == "/private left out" {
							path = filepath.Join(g.top, file)
						}
						if how != "as it is" {
							path = ways[how](g, rnd, path)
						}
						if path == "" {
							continue
						}
						n, l := g.check(file, at.name+", "+how, path)
						mu.Lock()
						tries, leaks, met[how] = tries+n, leaks+l, met[how]+1
						mu.Unlock()
					}
				})
			}
		}
	})
	t.Logf("%d calls, %d came by what they should not; ways: %v", tries, leaks, met)
	if len(met) < 12 || tries < 3000 {
		t.Errorf("only %d calls, %v", tries, met)
	}
}

// TestSpellingsWalk: several of the ways at once, in any order: a link to a name in capitals, through .. from a
// folder that is a link.
func TestSpellingsWalk(t *testing.T) {
	const paths = 100
	all := slices.Sorted(maps.Keys(ways))
	var mu sync.Mutex
	tries, leaks, same, deep := 0, 0, 0, 0
	t.Run("all", func(t *testing.T) {
		for i := range uint64(paths) {
			t.Run(strconv.Itoa(int(i)), func(t *testing.T) {
				t.Parallel()
				r := rand.New(rand.NewPCG(118, 700+i)) // one of its own, or which comes first would matter
				dir, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				at := places[r.IntN(len(places))]
				g := guard(t, filepath.Join(dir, at.in), at.from)
				files := slices.Concat(denied, denied, readOnly)
				file := files[r.IntN(len(files))]
				path, err := filepath.Rel(g.cwd, filepath.Join(g.top, file))
				if err != nil {
					t.Fatal(err)
				}
				how := []string{at.name}
				for range 2 + r.IntN(4) {
					name := all[r.IntN(len(all))]
					if next := ways[name](g, r, path); next != "" && len(next) < 800 {
						path, how = next, append(how, name)
					}
				}
				is := g.is(g.abs(path), filepath.Join(g.top, file))
				n, l := g.check(file, strings.Join(how, ", "), path)
				mu.Lock()
				defer mu.Unlock()
				tries, leaks, deep = tries+n, leaks+l, max(deep, len(how)-1)
				if is {
					same++
				}
			})
		}
	})
	t.Logf("%d calls, %d came by what they should not; %d of %d paths led to the file, by up to %d ways", tries, leaks, same, paths, deep)
	if same < 40 {
		t.Errorf("only %d paths led to the file", same)
	}
}
