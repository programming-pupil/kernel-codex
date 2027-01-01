package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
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

// TestPermissionProfiles: what holds in a turn of exec's, by everybody who has a say: what comes of a look at the keys,
// of a patch in src, of which nobody is asked; which name the commands see; and what the user reads of it.
func TestPermissionProfiles(t *testing.T) {
	bashed(t, nil)
	const limits = "[permissions.shop.filesystem.\":workspace_roots\"]\n\"src\" = \"read\"\n\"keys\" = \"read\"\n"
	const office = "default_permissions = \"corp\"\n[allowed_permission_profiles]\n\":read-only\" = true\ncorp = true\n[permissions.corp]\nextends = \":workspace\"\n"
	for _, tt := range []struct {
		name               string
		user, project, req string
		args               []string
		keys, src          bool   // that may be read, that may be written
		named              string // what a command sees
		header, says       string // "": no such line, nothing
	}{
		{name: "nobody says anything", keys: true, src: true, named: ":workspace"},
		{name: "the user's", user: shopProfile, src: true, named: "shop", header: "shop"},
		{name: "the command line", user: shopProfile, args: []string{"-permission-profile", ":read-only"}, keys: true, named: ":read-only", header: ":read-only"},
		{name: "-yolo", user: shopProfile, args: []string{"-yolo"}, keys: true, src: true, named: ":danger-full-access", header: ":danger-full-access"},
		{name: "a project's", user: shopProfile, project: limits, named: "shop", header: "shop, less what .kcodex/config.toml does not let"},
		{name: "a project's, and -yolo", project: "default_permissions = \"ours\"\n[permissions.ours]\nextends = \":workspace\"\n[permissions.ours.filesystem.\":workspace_roots\"]\nkeys = \"deny\"\n", args: []string{"-yolo"}, src: true, named: ":danger-full-access", header: ":danger-full-access, less what .kcodex/config.toml does not let"},
		{name: "the office's", user: shopProfile, req: office, src: true, named: "corp", header: "corp, in the place of shop", says: "warning: permissions shop (HOME/config.toml:1) are not to be had: the requirements have corp in their place."},
		{name: "what nobody may read", req: "[permissions.filesystem]\ndeny_read = [\"/**/k.txt\"]\n", src: true, named: ":workspace", header: ":workspace, less what ~/requirements.toml does not let"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home, _ := backroom(t, tt.user, tt.project, tt.req)
			useTerminal(t, false)
			m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"keys/k.txt"}`), modeltest.Call("c2", "exec_command", `{"cmd":"printenv KCODEX_PERMISSION_PROFILE"}`)), modeltest.Answer("好了。"))
			useModel(t, m)
			code, _, errs := runKcodex(t, append(append([]string{"exec"}, tt.args...), "看看")...)
			if code != 0 {
				t.Fatalf("exit %d: %s", code, errs)
			}
			errs = strings.ReplaceAll(errs, whereis.Real(home), "HOME")
			errs = strings.ReplaceAll(errs, home, "HOME")
			got := map[string]string{}
			for _, it := range m.Prompts()[1].Input {
				if it.IsToolOutput() {
					got[it.CallID] = it.Output
				}
			}
			if (got["c1"] == "fake\n") != tt.keys || !strings.Contains(got["c2"], "Output:\n"+tt.named+"\n") {
				t.Errorf("%q", got)
			}
			_, line, _ := strings.Cut(errs, "\npermissions: ")
			if line = firstLine(line); line != tt.header {
				t.Errorf("the header says %q, want %q", line, tt.header)
			}
			if tt.says != "" != strings.Contains(errs, "warning: permissions") || !strings.Contains(errs, tt.says) {
				t.Errorf("stderr:\n%s", errs)
			}
			code, out, errs := runKcodex(t, append(append([]string{"debug", "access"}, strings.Fields(strings.Replace(strings.Join(tt.args, " "), "-yolo", "-permission-profile :danger-full-access", 1))...), "src/b.txt", "keys/k.txt")...)
			if code != 0 || strings.Contains(out, "src/b.txt\n  read yes, write yes") != tt.src || strings.Contains(out, "keys/k.txt\n  read yes") != tt.keys {
				t.Errorf("debug access: exit %d\n%s%s", code, out, errs)
			}
		})
	}
}

// TestPermissionProfilesYolo: who has every call run has said yes to what a project would have them asked about; not to
// what it shuts. The model, and the header, say as much.
func TestPermissionProfilesYolo(t *testing.T) {
	bashed(t, nil)
	backroom(t, "", "default_permissions = \"ours\"\n[permissions.ours]\nextends = \":read-only\"\n", "")
	patch := func(id, file string) codexapi.Item {
		b, err := json.Marshal(map[string]string{"cmd": "apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: " + file + "\n+x\n*** End Patch\nEOF"})
		if err != nil {
			t.Fatal(err)
		}
		return modeltest.Call(id, "exec_command", string(b))
	}
	for _, tt := range []struct{ more, header, told string }{
		{"", ":danger-full-access", ""},
		{"[permissions.ours.filesystem.\":workspace_roots\"]\nkeys = \"deny\"\n", ":danger-full-access, less what .kcodex/config.toml does not let", "  everything: read and change\n  \"keys\": shut\n"},
	} {
		file := filepath.Join(".kcodex", "config.toml")
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(b, tt.more...), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove("src/b.txt")
		m := modeltest.New(t, modeltest.Calls(patch("c1", "src/b.txt"), patch("c2", "keys/b.txt")), modeltest.Answer("好了。"))
		useModel(t, m)
		code, _, errs := runKcodex(t, "exec", "-yolo", "写两个文件")
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errs)
		}
		_, line, _ := strings.Cut(errs, "\npermissions: ")
		if line = firstLine(line); line != tt.header {
			t.Errorf("the header says %q, want %q", line, tt.header)
		}
		for name, want := range map[string]bool{"src/b.txt": true, "keys/b.txt": tt.more == ""} {
			if _, err := os.Stat(name); (err == nil) != want {
				t.Errorf("%q: %s: %v", tt.more, name, err)
			}
		}
		_ = os.Remove("keys/b.txt")
		told := strings.Join(slices.Collect(fragment.Told(m.Prompts()[0].Input, fragment.Permissions)), "")
		if !strings.Contains(told, tt.told) || tt.told == "" && told != "" {
			t.Errorf("it is told\n%s", told)
		}
	}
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

// TestPermissionProfilesGoOn: a session goes on by what it went by, and so does a fork of it, if nobody says anything
// else; but everything it may not touch because it might once.
func TestPermissionProfilesGoOn(t *testing.T) {
	type step struct {
		args   []string
		user   string // the config from here on
		header string
		says   string
		code   int
	}
	const narrow = "-permission-profile"
	for _, tt := range []struct {
		name  string
		first []string
		steps []step
	}{
		{"what it went by", []string{narrow, "shop"}, []step{
			{args: []string{"resume", "ID"}, header: "shop"},
			{args: []string{"fork", "ID"}, header: "shop"},
			{args: []string{"resume", narrow, ":read-only", "ID"}, header: ":read-only"},
			{args: []string{"resume", "ID"}, header: ":read-only"},
			{args: []string{"resume", "ID"}, user: "model = \"gpt-6-luna\"\n", header: ":read-only"},
			{args: []string{"sessions", "rollback", "-turns", "3", "ID"}}, // all since it came to be :read-only
			{args: []string{"resume", "ID"}, header: ":read-only"},
		}},
		{"what is in it now", []string{narrow, "shop"}, []step{
			{args: []string{"resume", "ID"}, user: "default_permissions = \":workspace\"\n[permissions.shop]\nextends = \":read-only\"\n", header: "shop"},
			{args: []string{"resume", "ID"}, user: "model = \"gpt-6-luna\"\n", says: `the session: there is no permission profile "shop"`, code: 1},
			{args: []string{"fork", "ID"}, user: "model = \"gpt-6-luna\"\n", says: `the session: there is no permission profile "shop"`, code: 1},
			{args: []string{"resume", narrow, ":workspace", "ID"}, user: "model = \"gpt-6-luna\"\n"},
		}},
		{"everything", []string{"-yolo"}, []step{
			{args: []string{"resume", "ID"}, says: "the session went by :danger-full-access, and goes on by :workspace: who wants that again says so again"},
			{args: []string{"resume", "-yolo", "ID"}, header: ":danger-full-access"},
			{args: []string{"resume", narrow, ":danger-full-access", "ID"}, header: ":danger-full-access"},
			{args: []string{"resume", "ID"}, user: "default_permissions = \":danger-full-access\"\n", header: ":danger-full-access"},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bashed(t, nil)
			named := strings.Replace(shopProfile, "\"shop\"", "\":workspace\"", 1)
			home, _ := backroom(t, named, "", "")
			useTerminal(t, false)
			var replies []modeltest.Reply
			for _, st := range append(tt.steps, step{}) {
				if st.code == 0 && (st.args == nil || st.args[0] != "sessions") {
					replies = append(replies, modeltest.Answer("好了。"))
				}
			}
			useModel(t, modeltest.New(t, replies...))
			id, _ := execRun(t, append(tt.first, "一")...)
			for i, st := range tt.steps {
				if st.user != "" {
					if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(st.user), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				args := strings.Split(strings.ReplaceAll(strings.Join(st.args, "\n"), "ID", id), "\n")
				if args[0] != "sessions" {
					args = append(append([]string{"exec"}, args...), "二")
				}
				code, _, errs := runKcodex(t, args...)
				_, line, _ := strings.Cut(errs, "\npermissions: ")
				if code != st.code || firstLine(line) != st.header || !strings.Contains(errs, st.says) || st.says == "" && strings.Contains(errs, "warning: the session went by") {
					t.Fatalf("step %d: exit %d: %s", i+1, code, errs)
				}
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

// TestPermissionProfilesChange: a session comes to go by another of the profiles there are, or hears that there is none
// of that name. What it was told before stays where it is: the server has read it, and need not again.
func TestPermissionProfilesChange(t *testing.T) {
	backroom(t, shopProfile, "", "")
	got := debugCache(t, "-dry", "一", "/permissions :read-only", "二", "/permissions shop", "三")
	if n := strings.Count(got, "the first "); n != 2 || strings.Contains(got, "BREAKS") || !strings.Contains(got, "\npermissions=:read-only\n") || !strings.Contains(got, "\npermissions=shop\n") {
		t.Errorf("it prints\n%s", got)
	}
	// What the project has for shop is not for the others: whoever goes over to them hears of it.
	if err := os.WriteFile(filepath.Join(".kcodex", "config.toml"), []byte("[permissions.shop.filesystem.\":workspace_roots\"]\nsrc = \"read\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := runKcodex(t, "debug", "cache", "-dry", "一", "/permissions :workspace", "二"); code != 0 || strings.Count(errs, "describes the permission profile shop, and nothing there says that it holds") != 1 {
		t.Errorf("exit %d, and it says\n%s", code, errs)
	}
	for _, tt := range []struct {
		args []string
		says string
	}{
		{[]string{"/permissions nope"}, `there is no permission profile "nope"`},
		{[]string{"/permissions"}, "/permissions needs a value"},
		{[]string{"-yolo", "/permissions :read-only"}, "with -yolo nobody is asked about a command"},
	} {
		if code, _, errs := runKcodex(t, append(append([]string{"debug", "cache", "-dry"}, tt.args...), "一")...); code == 0 || !strings.Contains(errs, tt.says) {
			t.Errorf("%q: exit %d: %s", tt.args, code, errs)
		}
	}
	// The office has its say in the middle of a session too.
	backroom(t, shopProfile, "", "default_permissions = \":read-only\"\n[allowed_permission_profiles]\n\":read-only\" = true\n\":workspace\" = true\n")
	if code, _, errs := runKcodex(t, "debug", "cache", "-dry", "一", "/permissions :workspace", "二"); code != 0 {
		t.Errorf("one the office allows: exit %d: %s", code, errs)
	}
	if code, _, errs := runKcodex(t, "debug", "cache", "-dry", "一", "/permissions :danger-full-access", "二"); code == 0 || !strings.Contains(errs, "permissions :danger-full-access: the requirements allow :read-only, :workspace") {
		t.Errorf("one it does not: exit %d: %s", code, errs)
	}
}
