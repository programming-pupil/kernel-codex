package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// Lesson 119.

const shopProfile = `default_permissions = "shop"
[permissions.shop]
description = "nobody looks at the keys"
extends = ":workspace"
[permissions.shop.filesystem.":workspace_roots"]
"keys" = "deny"
`

// backroom is a project with keys/k.txt and a folder of its own, that the user trusts, and kcodex's home with user in
// its config and req for the requirements; the working directory is in there.
func backroom(t *testing.T, user, project, req string) (home, dir string) {
	t.Helper()
	dir = whereis.Real(t.TempDir())
	home = configHome(t, user+"\n[projects."+`"`+dir+`"`+"]\ntrust_level = \"trusted\"\n", "")
	t.Setenv("HOME", home)
	files := map[string]string{"keys/k.txt": "fake\n", "src/a.txt": "a\n", ".git/HEAD": "", ".kcodex/config.toml": project}
	for name, text := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for file, text := range map[string]string{filepath.Join(home, "requirements.toml"): req, filepath.Join(home, "rules", "a.rules"): `prefix_rule(["printenv"])` + "\n"} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return home, dir
}

// TestPermissionProfilesStop: what is not to be had is said before anything is sent.
func TestPermissionProfilesStop(t *testing.T) {
	for _, tt := range []struct {
		name, user, req string
		args            []string
		code            int
		says            string
	}{
		{"no such", "", "", []string{"-permission-profile", "nope"}, 1, `-c: there is no permission profile "nope": there are :read-only, :workspace, :danger-full-access`},
		{"no name", "", "", []string{"-permission-profile", ""}, 2, "kcodex debug access -list shows them"},
		{"not chosen", strings.Replace(shopProfile, "default_permissions = \"shop\"\n", "", 1), "", nil, 1, "describes the permission profile shop, and nothing says that it holds"},
		{"the old way", "sandbox_mode = \"read-only\"\n", "", nil, 1, "default_permissions = \":read-only\""},
		{"-yolo and another", "", "", []string{"-yolo", "-permission-profile", ":read-only"}, 1, "nobody is asked about a command then, and nothing keeps one to that"},
		{"-yolo, not allowed", "", "default_permissions = \":read-only\"\n[allowed_permission_profiles]\n\":read-only\" = true\n", []string{"-yolo"}, 1, "permissions :danger-full-access: the requirements allow :read-only"},
		{"-yolo, and files to keep", "", "[permissions.filesystem]\ndeny_read = [\"/keys\"]\n", []string{"-yolo"}, 1, "the requirements have files that are not to be read"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			backroom(t, tt.user, "", tt.req)
			useModel(t, modeltest.New(t)) // it is not asked
			code, _, errs := runKcodex(t, append(append([]string{"exec"}, tt.args...), "看看")...)
			if code != tt.code || !strings.Contains(errs, tt.says) {
				t.Errorf("exit %d: %s", code, errs)
			}
		})
	}
}

// TestPermissionProfilesWho: whose line each is, and which gives nothing; which profiles there are.
func TestPermissionProfilesWho(t *testing.T) {
	home, dir := backroom(t, shopProfile+"[permissions.more]\nextends = \":read-only\"\n", "[permissions.shop.filesystem]\n\":root\" = \"write\"\n[permissions.shop.filesystem.\":workspace_roots\"]\nsrc = \"read\"\n", "")
	ask := func(args ...string) string {
		code, out, errs := runKcodex(t, append([]string{"debug", "access"}, args...)...)
		if code != 0 {
			t.Errorf("exit %d: %s", code, errs)
		}
		return strings.ReplaceAll(strings.ReplaceAll(out, dir, "DIR"), home, "HOME")
	}
	out := ask("keys", "src/a.txt")
	for _, want := range []string{
		"permissions shop\n  :root                  read   /\n  :workspace_roots       write  DIR\n",
		"\n  :workspace_roots/keys  deny   DIR/keys (~/config.toml:6)\n",
		"\nless what .kcodex/config.toml takes away:\n  :root                 write  / (.kcodex/config.toml:2)\n  :workspace_roots/src  read   DIR/src (.kcodex/config.toml:4)\n",
		"\nnote: :root = write (.kcodex/config.toml:2) gives nothing here: :root = read does not let it\n",
		"\nkeys\n  read no, write no: :workspace_roots/keys = deny (~/config.toml:6)\n",
		"\nsrc/a.txt\n  read yes, write only if you agree: :workspace_roots/src = read (.kcodex/config.toml:4)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if out, want := ask("-list"), "  :read-only\n  :workspace\n  :danger-full-access\n  more\n* shop                 nobody looks at the keys\n"; out != want {
		t.Errorf("%s\nwant\n%s", out, want)
	}
	if code, _, _ := runKcodex(t, "debug", "access", "-list", "a"); code != 2 {
		t.Errorf("-list with a path: exit %d", code)
	}
	if _, out, _ := runKcodex(t, "debug", "config"); !strings.Contains(out, "it says what may be read and written here. That takes away from what you say, and gives nothing") || strings.Contains(out, "src = \"read\"") {
		t.Errorf("debug config:\n%s", out)
	}
}
