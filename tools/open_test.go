package tools_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/images"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestOneWayIn: in this package files are opened in open.go and nowhere else, so that there is no tool that forgets
// to ask whether it may. A look that opens nothing (Stat) is for its own sake no way in.
func TestOneWayIn(t *testing.T) {
	opens := []string{"Open", "OpenFile", "ReadFile", "ReadDir", "OpenRoot", "OpenInRoot", "DirFS", "FS", "Create", "CreateTemp", "WriteFile", "Rename", "Remove", "RemoveAll", "Link", "Symlink", "Mkdir", "MkdirAll", "CopyFS"}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 20 {
		t.Fatal(files, err)
	}
	found := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			s, ok := n.(*ast.SelectorExpr)
			if !ok || !slices.Contains(opens, s.Sel.Name) {
				return true
			}
			on := ""
			switch x := s.X.(type) {
			case *ast.Ident:
				on = x.Name
			case *ast.SelectorExpr:
				on = x.Sel.Name
			}
			if on != "os" && on != "root" && on != "dir" {
				return true
			}
			if found++; name != "open.go" {
				t.Errorf("%s opens a file itself: %s.%s", name, on, s.Sel.Name)
			}
			return true
		})
	}
	if found < 3 {
		t.Errorf("only %d found: does the test still look at the right thing?", found)
	}
}

// doorFor is a door for who works in dir, by lines below :workspace_roots; what else there is may be read.
func doorFor(t *testing.T, dir string, lines map[string]any) *door.Door {
	t.Helper()
	files, _, err := access.ReadFiles(map[string]any{access.Root: "read", access.Workspace: lines})
	if err != nil {
		t.Fatal(err)
	}
	d, err := (&door.Permissions{Profile: access.Profile{Name: "shop", Files: files}}).At(dir)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReadingAsks: what the permissions shut is not read, by no tool and by no name for it; what they say is in
// the answer; and nobody is asked first about what will not be opened.
func TestReadingAsks(t *testing.T) {
	dir := t.TempDir()
	picture := string(encoded(t, asPNG))
	put(t, dir, map[string]string{"config/secrets.yaml": "token: fake\n", "config/app.yaml": "port: 1\n", "private/a.png": picture, "b.png": picture, "private/.env": "K=fake\n"})
	for name, to := range map[string]string{"s": "config/secrets.yaml", "p": "private", "a": "private/a.png", "up": "../"} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, of := range map[string]string{"twin.yaml": "config/secrets.yaml", "twin.png": "private/a.png"} {
		if err := os.Link(filepath.Join(dir, of), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	turn := tools.Turn{Cwd: dir, Images: images.Original, Door: doorFor(t, dir, map[string]any{".": "write", "config/secrets.yaml": "deny", "private": "deny"}),
		Draw: func(context.Context, string, tools.Drawing) (tools.Drawn, error) { return tools.Drawn{}, nil }}
	r := tools.MustRegistry(tools.ReadFile(root), tools.ListDir(root), tools.ViewImage(root), tools.ImageGen(root))
	free := tools.MustRegistry(tools.ViewImage(nil), tools.ImageGen(nil))
	ask := func(r *tools.Registry, name, path string) string {
		space, name, ok := strings.Cut(name, ".")
		if !ok {
			space, name = "", space
		}
		args := map[string]any{"path": path}
		if name == tools.ImageGenName {
			args = map[string]any{"prompt": "a cat", "referenced_image_paths": []string{path}}
		}
		b, _ := json.Marshal(args)
		call := codexapi.Item{Type: "function_call", CallID: "c", Namespace: space, Name: name, Arguments: string(b)}
		ctx := tools.WithTurn(context.Background(), turn)
		if a := r.Approval(ctx, call); name != tools.ImageGenName && a.Need != approval.Free {
			t.Errorf("%s %s: somebody is asked", name, path)
		}
		return r.Run(ctx, call)
	}
	const gen = tools.ImageGenNamespace + "." + tools.ImageGenName
	shut := map[string][]string{
		"read_file":  {"config/secrets.yaml", "./config/../config/secrets.yaml", "config//secrets.yaml", "s", "twin.yaml", "private/.env", "p/.env", "private/none"},
		"list_dir":   {"private", "private/", "p", "private/../private", "private/none"},
		"view_image": {"private/a.png", "a", "p/a.png", "twin.png", "private/none.png"},
		gen:          {"private/a.png", "a", "p/a.png", "twin.png", dir + "/private/a.png", "private/none.png"},
	}
	for name, paths := range shut {
		for _, path := range paths {
			if got := ask(r, name, path); !strings.Contains(got, " is not to be read: the permissions have \":workspace_roots/") || !strings.Contains(got, "Nobody can be asked") || strings.Contains(got, "fake") {
				t.Errorf("%s %s: %q", name, path, got)
			}
		}
	}
	for _, name := range []string{"view_image", gen} {
		for _, path := range append(shut["view_image"], dir+"/private/a.png", "../"+filepath.Base(dir)+"/a", "/../"+dir+"//private/./a.png") {
			if got := ask(free, name, path); !strings.Contains(got, "is not to be read") {
				t.Errorf("without a root, %s %s: %q", name, path, got)
			}
		}
		if got := ask(free, name, "b.png"); strings.Contains(got, "error") {
			t.Errorf("%s: %q", name, got)
		}
	}
	for name, want := range map[string]string{"config/app.yaml": "port: 1\n", "../x": "error: openat ../x: path escapes from parent", "/etc/hosts": "error: openat /etc/hosts: path escapes from parent"} {
		if got := ask(r, "read_file", name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	// The names of what is in a folder are not what is in the files.
	if got := ask(r, "list_dir", "config"); got != "app.yaml\nsecrets.yaml\n" {
		t.Errorf("%q", got)
	}
	if tools.IsPicture(turn, "private/a.png") || !tools.IsPicture(turn, "b.png") {
		t.Error("IsPicture")
	}
}

// TestSeenWhileLinksMove: view_image looks at the file before it opens it, and a link goes to and fro in between. The model never sees the picture that is shut.
func TestSeenWhileLinksMove(t *testing.T) {
	dir := t.TempDir()
	picture := func(wide int) string {
		return string(encoded(t, func(w io.Writer, _ image.Image) error { return asPNG(w, image.NewGray(image.Rect(0, 0, wide, 30))) }))
	}
	put(t, dir, map[string]string{"open.png": picture(40), "shut.png": picture(50)})
	if err := os.Symlink("open.png", filepath.Join(dir, "l.png")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	ctx, stop := context.WithCancel(tools.WithTurn(t.Context(), tools.Turn{Cwd: dir, Images: images.Original, Door: doorFor(t, dir, map[string]any{".": "read", "shut.png": "deny"})}))
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; ctx.Err() == nil; i++ {
			if os.Symlink([]string{"shut.png", "open.png"}[i%2], filepath.Join(dir, "l2")) == nil {
				_ = os.Rename(filepath.Join(dir, "l2"), filepath.Join(dir, "l.png"))
			}
			if i%64 == 63 { // it leads to the open one, for a while
				time.Sleep(time.Millisecond)
			}
		}
	})
	shown := func(r *tools.Registry, path string) (said, picture string) {
		got, _ := r.RunOutput(ctx, codexapi.Item{Type: "function_call", CallID: "c", Name: "view_image", Arguments: `{"path":"` + path + `"}`})
		for _, p := range got.Parts {
			picture += p.ImageURL
		}
		return got.String(), picture // as text, one is like the other: [image]
	}
	for name, at := range map[string]*os.Root{"below a root": root, "without one": nil} {
		r, n := tools.MustRegistry(tools.ViewImage(at)), map[string]int{}
		_, good := shown(r, "open.png")
		for i := 0; i < 1000 || i < 20_000 && min(n["good"], n["no"]) < 20; i++ {
			switch said, got := shown(r, "l.png"); {
			case strings.HasPrefix(said, "error: ") && got == "":
				n["no"]++
			case got == good && strings.HasPrefix(got, "data:image/png;base64,"):
				n["good"]++
			default:
				n["another"]++
			}
		}
		if n["another"] > 0 || min(n["good"], n["no"]) < 20 {
			t.Errorf("%s: %v", name, n)
		}
		t.Log(name, n)
	}
	stop()
	wg.Wait()
}

// TestSavedOutputsAsk: a saved output may be read though no line is about it, and not if one shuts it.
func TestSavedOutputsAsk(t *testing.T) {
	dir, home := t.TempDir(), t.TempDir()
	out := spill.Open(home, "s1", nil, spill.Limits{})
	kept := out.Save(strings.Repeat("a line\n", 10))
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r := tools.MustRegistry(tools.ReadFile(root))
	for line, want := range map[string]string{"": "a line\n", home: "error: "} {
		table := map[string]any{access.Workspace: "write"}
		if line != "" {
			table[line] = "deny"
		}
		files, _, err := access.ReadFiles(table)
		if err != nil {
			t.Fatal(err)
		}
		d, err := (&door.Permissions{Profile: access.Profile{Files: files}}).At(dir, out.Folders()...)
		if err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]string{"path": kept.Path})
		got := r.Run(tools.WithTurn(context.Background(), tools.Turn{Cwd: dir, Outputs: out, Door: d}), codexapi.Item{Type: "function_call", CallID: "c", Name: "read_file", Arguments: string(args)})
		if !strings.HasPrefix(got, want) {
			t.Errorf("%v: %q, want %q…", slices.Collect(maps.Keys(table)), got, want)
		}
	}
}
