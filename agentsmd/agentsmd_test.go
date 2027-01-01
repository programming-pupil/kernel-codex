//go:build unix

package agentsmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// tree makes files, by their paths under a new directory, which it returns. A
// path that ends in / is a folder. The directory is a repository.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, top, map[string]string{".git/HEAD": "ref: refs/heads/main\n"})
	put(t, top, files)
	return top
}

func put(t *testing.T, top string, files map[string]string) {
	t.Helper()
	for path, text := range files {
		full := filepath.Join(top, path)
		dir := filepath.Dir(full)
		if strings.HasSuffix(path, "/") {
			dir = full
		}
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatal(err)
		}
		if dir != full {
			if err := os.WriteFile(full, []byte(text), 0o666); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// read is the Rules c has for dir.
func read(t *testing.T, c Config, dir string) (Rules, []string) {
	t.Helper()
	user, err := c.readUser()
	if err != nil {
		t.Fatal(err)
	}
	files, warnings := c.readProject(dir)
	return join(dir, user, c.session(), files), warnings
}

// TestFind: one file of each folder, from the project's root down to where the
// session works, in the order the names are looked for; the user's own first.
func TestFind(t *testing.T) {
	for _, tt := range []struct {
		name  string
		files map[string]string
		c     Config // Home is under the tree
		dir   string
		want  string
	}{
		{"the user's, the project's, the folder's",
			map[string]string{"home/AGENTS.md": "\n我的\n\n", "AGENTS.md": "店里的\n", "api/AGENTS.md": "接口的\n", "api/orders/x.go": ""},
			Config{Home: "home"}, "api/orders", "我的\n\n--- project-doc ---\n\n店里的\n\n接口的"},
		{"none of the folders below, or beside", map[string]string{"AGENTS.md": "店里的", "api/AGENTS.md": "接口的", "web/AGENTS.md": "网页的"},
			Config{}, "web", "店里的\n\n网页的"},
		{"the user's alone", map[string]string{"home/AGENTS.md": "我的"}, Config{Home: "home"}, "", "我的"},
		{"an override goes in place of the one next to it, and of no other",
			map[string]string{"home/AGENTS.md": "我的", "home/AGENTS.override.md": "我今天的", "AGENTS.md": "店里的", "api/AGENTS.md": "接口的", "api/AGENTS.override.md": "我改的"},
			Config{Home: "home"}, "api", "我今天的\n\n--- project-doc ---\n\n店里的\n\n我改的"},
		{"an empty override: none for a project's folder, as if it were not there for the user's",
			map[string]string{"home/AGENTS.md": "我的", "home/AGENTS.override.md": " \n", "AGENTS.md": "店里的", "api/AGENTS.md": "接口的", "api/AGENTS.override.md": "\n"},
			Config{Home: "home"}, "api", "我的\n\n--- project-doc ---\n\n店里的"},
		{"other names, once the two are not there", map[string]string{"CLAUDE.md": "另一个的", "api/AGENTS.md": "接口的", "api/CLAUDE.md": "也有"},
			Config{Fallbacks: []string{"GEMINI.md", "CLAUDE.md"}}, "api", "另一个的\n\n接口的"},
		{"a folder of that name, and a name nobody asked for", map[string]string{"AGENTS.override.md/": "", "AGENTS.md": "店里的", "api/CLAUDE.md": "不读"}, Config{}, "api", "店里的"},
		{"a nearer root", map[string]string{"AGENTS.md": "外面的", "lib/.git": "gitdir: elsewhere", "lib/AGENTS.md": "库的"}, Config{}, "lib", "库的"},
		{"another marker", map[string]string{"AGENTS.md": "外面的", "api/go.mod": "", "api/AGENTS.md": "接口的", "api/orders/AGENTS.md": "订单的"},
			Config{RootMarkers: []string{"go.mod"}}, "api/orders", "接口的\n\n订单的"},
		{"no root is found: only where it works", map[string]string{"AGENTS.md": "店里的", "api/AGENTS.md": "接口的"},
			Config{RootMarkers: []string{"no-such-marker-81"}}, "api", "接口的"},
		{"no root is looked for", map[string]string{"AGENTS.md": "店里的", "api/AGENTS.md": "接口的"}, Config{RootMarkers: []string{}}, "api", "接口的"},
		{"nothing", map[string]string{"AGENTS.md": "\n\n"}, Config{Home: "home"}, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			top := tree(t, tt.files)
			if tt.c.Home != "" {
				tt.c.Home = filepath.Join(top, tt.c.Home)
			}
			dir := filepath.Join(top, tt.dir)
			got, warnings := read(t, tt.c, dir)
			if got.Text != tt.want || len(warnings) > 0 {
				t.Errorf("got\n%s\nwant\n%s\nwarnings %q", got.Text, tt.want, warnings)
			}
			if inProject := slices.ContainsFunc(got.Sources, func(s Source) bool { return !s.User }); (got.Dir == dir) != inProject || !inProject && got.Dir != "" {
				t.Errorf("of the project: %t; the directory is %q", inProject, got.Dir)
			}
		})
	}
}

// TestSpecialFiles: a link is what it points to; a pipe is no file, and
// nobody waits for it; a file that is not to be read is left out, and said to
// be; what is no UTF-8 can be sent all the same.
func TestSpecialFiles(t *testing.T) {
	top := tree(t, map[string]string{"docs/rules.md": "规矩在这\n", "api/": "", "web/AGENTS.md": "锁着的", "bin/AGENTS.md": "坏\xff的"})
	if err := os.Symlink("docs/rules.md", filepath.Join(top, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(top, "api/AGENTS.override.md"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(top, "web/AGENTS.md"), 0); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{"api": "规矩在这", "web": "规矩在这", "bin": "规矩在这\n\n坏\uFFFD的"} {
		if dir == "web" && os.Geteuid() == 0 {
			continue // root reads everything
		}
		got, warnings := read(t, Config{}, filepath.Join(top, dir))
		if got.Text != want {
			t.Errorf("%s: got %q, want %q", dir, got.Text, want)
		}
		if locked := dir == "web"; len(warnings) != 0 != locked || locked && !strings.Contains(warnings[0], filepath.Join(top, "web/AGENTS.md")) {
			t.Errorf("%s: warnings %q", dir, warnings)
		}
	}
}

// TestMaxBytes: there is room for so many bytes of the project's files. The
// nearest folder has the first of it; what does not fit is cut off at the end
// of a line, and that is said, to the model and to the user. The user's own
// file takes none of it.
func TestMaxBytes(t *testing.T) {
	top := tree(t, map[string]string{
		"home/AGENTS.md": strings.Repeat("my own\n", 100),
		"AGENTS.md":      "one\ntwo, but not the last\nthree\n", // 4, 22, 6 bytes
		"api/AGENTS.md":  "four\nfive\n",                        // 10
	})
	root, api := filepath.Join(top, "AGENTS.md"), filepath.Join(top, "api/AGENTS.md")
	cut := func(path string, more string) string {
		return "[" + path + " is cut here: " + more + " more bytes were left out. Read the file for the rest before you act on it.]"
	}
	for _, tt := range []struct {
		max      int
		want     string
		kept     []int
		warnings int
	}{
		{42, "one\ntwo, but not the last\nthree\n\nfour\nfive", []int{32, 10}, 0},
		{41, "one\ntwo, but not the last\n\n" + cut(root, "6") + "\n\nfour\nfive", []int{26, 10}, 1},
		{35, "one\n\n" + cut(root, "28") + "\n\nfour\nfive", []int{4, 10}, 1}, // a byte short of the second line
		{10, cut(root, "32") + "\n\nfour\nfive", []int{0, 10}, 1},
		{9, "one\n\n" + cut(root, "28") + "\n\nfour\n\n" + cut(api, "5"), []int{4, 5}, 2}, // what the nearest leaves is for the next
		{1, cut(root, "32") + "\n\n" + cut(api, "10"), []int{0, 0}, 2},
	} {
		got, warnings := read(t, Config{Home: filepath.Join(top, "home"), MaxBytes: tt.max}, filepath.Join(top, "api"))
		_, project, _ := strings.Cut(got.Text, divider)
		if project != tt.want {
			t.Errorf("%d bytes: got\n%s\nwant\n%s", tt.max, project, tt.want)
		}
		if kept := []int{got.Sources[1].Kept, got.Sources[2].Kept}; !slices.Equal(kept, tt.kept) || got.Sources[1].Size != 32 || !got.Sources[0].User || got.Sources[0].Kept != 700 {
			t.Errorf("%d bytes: the sources are %+v", tt.max, got.Sources)
		}
		if len(warnings) != tt.warnings {
			t.Errorf("%d bytes: warnings %q", tt.max, warnings)
		}
	}

	big := tree(t, map[string]string{"AGENTS.md": strings.Repeat("0123456\n", DefaultMaxBytes/8+1)})
	got, warnings := read(t, Config{}, big)
	if got.Sources[0].Kept != DefaultMaxBytes || len(warnings) != 1 || !strings.HasPrefix(warnings[0], "Loaded only 32768 of 32776 bytes from "+big) {
		t.Errorf("without a limit set: %+v, %q", got.Sources, warnings)
	}
}

// TestFallbackNames: what is no file's name is not looked for: it would be a
// file of another folder.
func TestFallbackNames(t *testing.T) {
	top := tree(t, map[string]string{"secret.md": "外面的", "api/": "", "api/RULES.md": "接口的"})
	got, warnings := read(t, Config{RootMarkers: []string{}, Fallbacks: []string{"", "..", "../secret.md", "RULES.md"}}, filepath.Join(top, "api"))
	if got.Text != "接口的" || len(warnings) != 3 {
		t.Errorf("got %q, warnings %q", got.Text, warnings)
	}
}

// TestOwn: whose a rule is goes by the file it is in, and not by what the file says: a
// project can write the line that goes before a project's rules, and is not the user for it.
func TestOwn(t *testing.T) {
	top := tree(t, map[string]string{"home/AGENTS.md": "我的\n", "AGENTS.md": "店里的" + divider + "也是店里的", "api/AGENTS.md": "接口的"})
	for _, tt := range []struct {
		c    Config
		want string
	}{
		{Config{Home: filepath.Join(top, "home")}, "我的"},
		{Config{Home: filepath.Join(top, "home"), Session: "今天的\n"}, "我的\n\n今天的"},
		{Config{Session: "今天的"}, "今天的"},
		{Config{}, ""},
	} {
		if got, _ := read(t, tt.c, filepath.Join(top, "api")); got.Own != tt.want || !strings.HasSuffix(got.Text, "也是店里的\n\n接口的") {
			t.Errorf("%+v: the user's own are %q, want %q; all:\n%s", tt.c, got.Own, tt.want, got.Text)
		}
	}
}

// TestPermissions: what the permissions shut is not told, though a file of the project's leads there; the rest is.
func TestPermissions(t *testing.T) {
	top := tree(t, map[string]string{"AGENTS.md": "规矩在这", "keys/k.txt": "钥匙：假的", "web/x": "", "api/AGENTS.md": "接口的"})
	if err := os.Symlink("../keys/k.txt", filepath.Join(top, "web/AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	files, _, err := access.ReadFiles(map[string]any{access.Workspace: map[string]any{".": "write", "keys": "deny", "api/AGENTS.md": "deny"}})
	if err != nil {
		t.Fatal(err)
	}
	c := Config{Permissions: &door.Permissions{Profile: access.Profile{Name: "shop", Files: append(files, access.Line{At: top, Mode: access.Read})}}}
	for dir, line := range map[string]string{".": "", "web": ":workspace_roots/keys = deny", "api": ":workspace_roots/api/AGENTS.md = deny"} {
		got, warnings := read(t, c, filepath.Join(top, dir))
		if got.Text != "规矩在这" || (len(warnings) != 0) != (line != "") || line != "" && (!strings.Contains(warnings[0], line) || strings.Contains(warnings[0], "Nobody")) {
			t.Errorf("%s: %q, %q", dir, got.Text, warnings)
		}
	}
	c.Permissions.Profile.Files = []access.Line{{At: "x"}}
	if got, warnings := read(t, c, top); got.Text != "" || len(warnings) != 1 {
		t.Errorf("with no door to ask: %q, %q", got.Text, warnings)
	}
}
