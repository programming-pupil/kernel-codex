package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/cage"
)

// TestDebugSandbox: a command of the user's own, in each of the sandboxes, and what it was kept from.
func TestDebugSandbox(t *testing.T) {
	if s := cage.Here(); s.Err != nil {
		t.Skip(s.Err)
	}
	configHome(t, "", "")
	top := t.TempDir()
	for name, text := range map[string]string{
		"shop/config/secrets.yaml": "made-up\n", "shop/a.txt": "a\n", "shop/docs/b.txt": "b\n", "shop/app.log": "dial tcp 10.0.0.1:80: connect: connection refused\n",
		"shop.toml": "[filesystem]\n\":root\" = \"read\"\n[filesystem.\":workspace_roots\"]\n\".\" = \"write\"\n\"docs\" = \"read\"\n\"config/secrets.yaml\" = \"deny\"\n",
		"open.toml": "[filesystem]\n\":root\" = \"read\"\n[filesystem.\":workspace_roots\"]\n\".\" = \"write\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(top, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(top, "shop"))
	for name, tt := range map[string]struct {
		args      string
		code      int
		out, errs string // in them; "-": nothing
	}{
		"a key":                 {"-f ../shop.toml -- cat a.txt config/secrets.yaml", 1, "a\n", "config/secrets.yaml = deny"},
		"only read, and agreed": {"-f ../shop.toml -- touch docs/b.txt", 0, "-", "not held: "},
		"to the letter":         {"-f ../shop.toml -as whole -- touch docs/b.txt", 1, "-", "docs = read"},
		"it looks":              {"-f ../shop.toml -as look -- touch a.txt", 1, "-", "only looks, which writes nothing"},
		"a log":                 {"-f ../shop.toml -as look -- cat app.log", 0, "refused", "-"},
		"nothing is shut":       {"-f ../open.toml -- cat a.txt", 0, "a\n", "no sandbox: "},
		"its exit code":         {"-f ../shop.toml -- sh -c exit${IFS}3", 3, "-", "not held: "},
		"the rules":             {"-f ../shop.toml -rules", 0, "(allow default)\n; :workspace_roots/config/secrets.yaml = deny", "-"},
		"and for the terminal":  {"-f ../shop.toml -rules", 0, "(deny file-ioctl (ioctl-command ", "-"},
		"no such sandbox":       {"-as x -- true", 2, "-", "want look, agreed or whole"},
		"nothing to do":         {"", 2, "-", "Usage: "},
	} {
		code, out, errs := runKcodex(t, append([]string{"debug", "sandbox"}, strings.Fields(tt.args)...)...)
		has := func(s, want string) bool { return want == "-" && s == "" || want != "-" && strings.Contains(s, want) }
		if code != tt.code || !has(out, tt.out) || !has(errs, tt.errs) || strings.Contains(out, "made-up") {
			t.Errorf("%s: exit %d\n%s\n%s", name, code, out, errs)
		}
	}
}
