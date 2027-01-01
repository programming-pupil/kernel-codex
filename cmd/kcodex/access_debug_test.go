package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/whereis"
)

// TestDebugAccess: a table, and for each path which line of it says so.
func TestDebugAccess(t *testing.T) {
	configHome(t, "", "")
	top := t.TempDir()
	here := whereis.Real(top)
	for name, text := range map[string]string{
		"shop/.git/config": "", "shop/.git/HEAD": "ref: refs/heads/main\n", "shop/config/secrets.yaml": "", "shop/config/app.yaml": "", "shop/docs/a.md": "", "shop/web/a.js": "",
		"shop.toml": "description = \"小店\"\n[filesystem]\n\":root\" = \"read\"\n\":cache\" = \"write\"\n[filesystem.\":workspace_roots\"]\n\".\" = \"write\"\n\"docs\" = \"read\"\n" +
			"\"config\" = \"deny\"\n\"config/app.yaml\" = \"read\"\n\"**/*.env\" = \"deny\"\n",
		"bad.toml":   "[filesystem]\n\":cache\" = \"deny\"\n",
		"empty.toml": "",
	} {
		file := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("config", filepath.Join(top, "shop/c")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(here, "shop"))
	ask := func(args ...string) (int, string, string) {
		code, out, errs := runKcodex(t, append([]string{"debug", "access"}, args...)...)
		return code, strings.ReplaceAll(out, here, "TOP"), errs
	}
	code, out, errs := ask("-f", "../shop.toml", "docs/a.md", "config/secrets.yaml", "c/app.yaml", "web/.env", ".git/hooks/post-commit", "web/new.js", ".", "../other")
	want := `permissions shop
  :root                             read   /
  :workspace_roots/**/*.env         deny   TOP/shop, whatever fits below it
  :workspace_roots                  write  TOP/shop
  :workspace_roots/config           deny   TOP/shop/config
  :workspace_roots/config/app.yaml  read   TOP/shop/config/app.yaml
  :workspace_roots/docs             read   TOP/shop/docs
  in what may be written, these may only be read, there or not: .git .kcodex .agents .codex .aws
  note: ":workspace_roots/config/app.yaml = read" opens a part of what ":workspace_roots/config = deny" shuts

docs/a.md
  read yes, write only if you agree: :workspace_roots/docs = read
config/secrets.yaml
  read no, write no: :workspace_roots/config = deny
c/app.yaml
  read yes, write only if you agree: :workspace_roots/config/app.yaml = read
  it is config/app.yaml
web/.env
  read no, write no: :workspace_roots/**/*.env = deny
.git/hooks/post-commit
  read yes, write only if you agree: :workspace_roots = write, but for .git
web/new.js
  read yes, write yes: :workspace_roots = write
.
  read yes, write yes: :workspace_roots = write
  in it is TOP/shop/config, which is not to be read: :workspace_roots/config = deny
../other
  read yes, write only if you agree: :root = read
`
	if code != 0 || out != want || !strings.Contains(errs, "warning: ") || !strings.Contains(errs, ":cache") {
		t.Errorf("exit %d, %s\n%s", code, errs, out)
	}

	// The one a session has that was given none; and below the root of the project, from a folder in it.
	if code, out, _ := ask(); code != 0 || !strings.HasPrefix(out, "permissions :workspace\n  :root             read   /\n  :workspace_roots  write  TOP/shop\n") {
		t.Errorf("exit %d\n%s", code, out)
	}
	t.Chdir("web")
	if _, out, _ := ask("-f", "../../shop.toml", "../config/secrets.yaml"); !strings.Contains(out, ":workspace_roots/config           deny   TOP/shop/web/config, which is not there yet; TOP/shop/config\n") ||
		!strings.Contains(out, "the project's root as well: TOP/shop\n") || !strings.Contains(out, "\n../config/secrets.yaml\n  read no, write no: :workspace_roots/config = deny\n") {
		t.Errorf("from web:\n%s", out)
	}
	if code, out, errs := ask("-f", "../../bad.toml"); code != 1 || out != "" || !strings.Contains(errs, ":cache") {
		t.Errorf("exit %d, %q, %q", code, out, errs)
	}
	if code, out, errs := ask("-f", "../../empty.toml", "a.js"); code != 0 || !strings.HasSuffix(out, "a.js\n  read no, write no: no line is about it\n") || !strings.Contains(errs, "nothing may be read") {
		t.Errorf("exit %d, %q, %q", code, out, errs)
	}
	if code, _, _ := ask("-f", "../../gone.toml"); code != 1 {
		t.Errorf("no file: exit %d", code)
	}
}

// TestDebugAskedShut: the same table, and what it comes to for a command.
func TestDebugAskedShut(t *testing.T) {
	bashed(t, nil)
	configHome(t, "", "")
	workDir(t)
	top := t.TempDir()
	profile := filepath.Join(top, "shop.toml")
	for name, text := range map[string]string{profile: "[filesystem]\n\":root\" = \"read\"\n[filesystem.\":workspace_roots\"]\n\".\" = \"write\"\n\"keys\" = \"deny\"\n", "keys/k.txt": "fake\n", "open.txt": "x\n"} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		line string
		with bool
		code int
		want string
	}{
		{"cat keys/k.txt", true, 4, "│ cat keys/k.txt\ndoes not run, and you are not asked\nkeys/k.txt is not to be read, by your permissions: :workspace_roots/keys = deny\n"},
		{"cat keys/k.txt", false, 0, "│ cat keys/k.txt\nruns without asking\n"},
		{"cat open.txt", true, 0, "│ cat open.txt\nruns without asking\n"},
		{"cp keys/k.txt /dev/stdout", true, 3, "keys/k.txt is not to be read, by your permissions (:workspace_roots/keys = deny), and this has to do with it\n"},
	} {
		args := []string{"debug", "asked"}
		if tt.with {
			args = append(args, "-f", profile)
		}
		code, out, errs := runKcodex(t, append(args, tt.line)...)
		if code != tt.code || !strings.Contains(out, tt.want) || errs != "" {
			t.Errorf("%s, with %v: exit %d, %s\n%s", tt.line, tt.with, code, errs, out)
		}
	}
	if code, _, errs := runKcodex(t, "debug", "asked", "-f", filepath.Join(top, "gone.toml"), "ls"); code != 1 || errs == "" {
		t.Errorf("no such file: exit %d, %q", code, errs)
	}
}
