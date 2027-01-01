package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/door"
)

// said is a machine with config files on it: etc/ is the admin's, home/ kcodex's own folder, me/ the user's, and
// shop/ a project they trust, unless home/config.toml says otherwise.
func said(t *testing.T, files map[string]string) (Options, string) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"shop/.git/HEAD": "", "me/x": "", "etc/x": ""}
	for name, text := range files {
		all[name] = strings.ReplaceAll(text, "TMP", tmp)
	}
	if !strings.Contains(all["home/config.toml"], "[projects") {
		all["home/config.toml"] += "\n[projects." + quote(tmp+"/shop") + "]\ntrust_level = \"trusted\"\n"
	}
	ruleFiles(t, tmp, all)
	return Options{Home: tmp + "/home", SystemFile: tmp + "/etc/config.toml", Cwd: tmp + "/shop"}, tmp
}

// over are the -c of a command line, each "key=value".
func over(t *testing.T, texts ...string) (o Overrides) {
	t.Helper()
	for _, text := range texts {
		if err := o.Set(text); err != nil {
			t.Fatal(err)
		}
	}
	return o
}

// picked are the permissions that hold, and what is said of them.
func picked(o Options, saved string) (*door.Permissions, []string, error) {
	s, err := Load(o)
	if err != nil {
		return nil, nil, err
	}
	if _, _, err := s.Enforce(); err != nil {
		return nil, nil, err
	}
	p, err := s.Profiles()
	if err != nil {
		return nil, nil, err
	}
	return p.Pick(saved)
}

// mayAt is what may be done with the file at path, by p, in the folder dir of tmp.
func mayAt(t *testing.T, p *door.Permissions, tmp, dir, path string) access.Mode {
	t.Helper()
	return lets(doorAt(t, p, tmp, dir), filepath.Join(tmp, dir, path))
}

// doorAt is the door of p for who works in dir.
func doorAt(t *testing.T, p *door.Permissions, tmp, dir string) *door.Door {
	t.Helper()
	p = p.Clone()
	p.Home = tmp + "/me"
	for _, t := range append([]*access.Profile{&p.Profile}, refs(p.Limits)...) { // the test may be below /tmp itself
		t.Files = slices.DeleteFunc(t.Files, func(l access.Line) bool { return l.At == access.SlashTmp })
	}
	d, err := p.At(filepath.Join(tmp, dir))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// lets is the most that d lets be done with path.
func lets(d *door.Door, path string) access.Mode {
	switch {
	case d.Ask(path, access.Write).OK:
		return access.Write
	case d.Ask(path, access.Read).OK:
		return access.Read
	}
	return access.Deny
}

func refs(all []access.Profile) (out []*access.Profile) {
	for i := range all {
		out = append(out, &all[i])
	}
	return out
}

const mine = `default_permissions = "mine"
[permissions.mine]
description = "the shop"
extends = ":workspace"
[permissions.mine.filesystem]
"~/notes" = "deny"
[permissions.mine.filesystem.":workspace_roots"]
"config" = "deny"
"config/app.yaml" = "read"
`

// TestPick goes through who says what holds: what comes of it for a few files of the shop, and what the user is told.
// Of each: src/a.go, config/app.yaml, config/secrets.yaml, docs/a.md, ../me/notes/a, ../other/x.
func TestPick(t *testing.T) {
	for name, tt := range map[string]struct {
		files       map[string]string
		flags       []string
		profile     string
		saved       string
		called, now string // the name asked for, and the one that holds
		want        string
		says        string // of the notes, or of the error if want is ""
	}{
		"nobody says anything": {want: "write write write write read read", now: ":workspace"},
		"one of kcodex's":      {files: map[string]string{"home/config.toml": "default_permissions = \":read-only\"\n"}, now: ":read-only", want: "read read read read read read"},
		"everything":           {files: map[string]string{"home/config.toml": "default_permissions = \":danger-full-access\"\n"}, now: ":danger-full-access", want: "write write write write write write"},
		"the user's":           {files: map[string]string{"home/config.toml": mine}, now: "mine", want: "write read deny write deny read"},
		"the command line":     {files: map[string]string{"home/config.toml": mine}, flags: []string{`default_permissions=":read-only"`}, now: ":read-only", want: "read read read read read read"},
		"-c adds a line":       {files: map[string]string{"home/config.toml": mine}, flags: []string{`permissions.mine.filesystem.:workspace_roots.src="read"`}, now: "mine", want: "read read deny write deny read"},
		"-c changes a line":    {files: map[string]string{"home/config.toml": mine}, flags: []string{`permissions.mine.filesystem.:workspace_roots.config="write"`}, now: "mine", want: "write read write write deny read"},
		"-p":                   {files: map[string]string{"home/config.toml": mine, "home/look.config.toml": "default_permissions = \":read-only\"\n"}, profile: "look", now: ":read-only", want: "read read read read read read"},
		"-p changes a line":    {files: map[string]string{"home/config.toml": mine, "home/look.config.toml": "[permissions.mine.filesystem.\":workspace_roots\"]\n\".\" = \"read\"\n"}, profile: "look", now: "mine", want: "read read deny read deny read"},
		"the system's, chosen": {files: map[string]string{"etc/config.toml": strings.Replace(mine, "default_permissions = \"mine\"\n", "", 1), "home/config.toml": "default_permissions = \"mine\"\n"}, now: "mine", want: "write read deny write deny read"},
		"the system's, not":    {files: map[string]string{"etc/config.toml": strings.Replace(mine, "default_permissions = \"mine\"\n", "", 1)}, now: ":workspace", want: "write write write write read read"},
		"the session's":        {files: map[string]string{"home/config.toml": mine}, saved: ":read-only", now: ":read-only", want: "read read read read read read"},
		"the session's, and -c": {files: map[string]string{"home/config.toml": mine}, saved: ":read-only", flags: []string{`default_permissions="mine"`}, now: "mine",
			want: "write read deny write deny read"},
		"the session's is gone":   {saved: "mine", says: `the session: there is no permission profile "mine": there are :read-only, :workspace, :danger-full-access`},
		"none of that name":       {files: map[string]string{"home/config.toml": "default_permissions = \"mien\"\n[permissions.mine]\n"}, says: `home/config.toml:1: there is no permission profile "mien"`},
		"not chosen":              {files: map[string]string{"home/config.toml": strings.Replace(mine, "default_permissions = \"mine\"\n", "", 1)}, says: `home/config.toml:1 describes the permission profile mine, and nothing says that it holds`},
		"not chosen, and not all": {files: map[string]string{"home/config.toml": "[permissions.keys.filesystem]\n\"~/keys\" = \"deny\"\n"}, says: `Write default_permissions = "keys" and, in [permissions.keys], extends = ":workspace"`},
		"only what it names":      {files: map[string]string{"home/config.toml": "default_permissions = \"a\"\n[permissions.a.filesystem.\":workspace_roots\"]\n\"docs\" = \"write\"\n"}, now: "a", want: "deny deny deny write deny deny", says: "home/config.toml:2: permissions a has no line about :root"},
		"said again, in other words": {files: map[string]string{"home/config.toml": "default_permissions = \"a\"\n[permissions.b]\nextends = \":workspace\"\n[permissions.b.filesystem]\n\"TMP/shop/docs\" = \"write\"\n\"TMP/shop/src\" = \"read\"\n\"TMP/shop/config\" = \"deny\"\n" +
			"[permissions.a]\nextends = \"b\"\n[permissions.a.filesystem.\":workspace_roots\"]\n\"docs\" = \"read\"\n\"src\" = \"write\"\n\"config\" = \"write\"\n"}, now: "a", want: "write deny deny read read read"},

		"an empty name": {files: map[string]string{"home/config.toml": "default_permissions = \"\"\n"}, says: "is the name of a profile"},
	} {
		t.Run(name, func(t *testing.T) {
			if tt.files == nil {
				tt.files = map[string]string{}
			}
			o, tmp := said(t, tt.files)
			o.Overrides, o.Profile = over(t, tt.flags...), tt.profile
			p, notes, err := picked(o, tt.saved)
			if tt.want == "" {
				if err == nil || !strings.Contains(strings.ReplaceAll(err.Error(), tmp, "TMP"), tt.says) {
					t.Fatalf("%v, want %q", err, tt.says)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if all := strings.ReplaceAll(strings.Join(notes, "\n"), tmp, "TMP"); !strings.Contains(all, tt.says) || tt.says == "" && all != "" {
				t.Errorf("it says %q, want %q", all, tt.says)
			}
			if p.InForce() != tt.now || tt.called != "" && p.Called() != tt.called || tt.called == "" && p.Called() != tt.now {
				t.Errorf("%s holds for %s", p.InForce(), p.Called())
			}
			var got []string
			for _, path := range []string{"src/a.go", "config/app.yaml", "config/secrets.yaml", "docs/a.md", "../me/notes/a", "../other/x"} {
				got = append(got, string(mayAt(t, p, tmp, "shop", path)))
			}
			if s := strings.Join(got, " "); s != tt.want {
				t.Errorf("%s, want\n%s", s, tt.want)
			}
		})
	}
}

// TestWrong: what nobody understands, or what would not be kept to, stops kcodex, with the file and the line.
func TestWrong(t *testing.T) {
	user := func(text string) map[string]string { return map[string]string{"home/config.toml": text} }
	for name, tt := range map[string]struct {
		files map[string]string
		says  string
	}{
		"a mode":             {user("default_permissions = \"a\"\n[permissions.a.filesystem]\n\"~/x\" = \"rw\"\n"), "home/config.toml:3: ~/x: "},
		"a path":             {user("default_permissions = \"a\"\n[permissions.a.filesystem]\n\"x\" = \"deny\"\n"), "home/config.toml:3: x: "},
		"a key":              {user("default_permissions = \"a\"\n[permissions.a]\nfile_system = {}\n"), "home/config.toml:3: permissions.a.file_system: that is nothing a profile has"},
		"a network":          {user("default_permissions = \"a\"\n[permissions.a.network]\ndomains = [\"a.test\"]\n"), "home/config.toml:3: permissions.a.network.domains: all that is known"},
		"a folder":           {user("default_permissions = \"a\"\n[permissions.a.workspace_roots]\nlib = true\n"), "workspace_roots: \"lib\": each is a folder"},
		"a circle":           {user("default_permissions = \"a\"\n[permissions.a]\nextends = \"b\"\n[permissions.b]\nextends = \"c\"\n[permissions.c]\nextends = \"b\"\n"), "home/config.toml:7: b is built on itself: b -> c -> b"},
		"itself":             {user("default_permissions = \"a\"\n[permissions.a]\nextends = \"a\"\n"), "a is built on itself: a -> a"},
		"on nothing":         {user("default_permissions = \"a\"\n[permissions.a]\nextends = \":none\"\n"), "home/config.toml:3: there is no permission profile \":none\""},
		"on everything":      {user("default_permissions = \"a\"\n[permissions.a]\nextends = \":danger-full-access\"\n"), "home/config.toml:3: a profile cannot be built on :danger-full-access"},
		"twice, in one file": {user("default_permissions = \"a\"\n[permissions.a.filesystem]\n\"~/x\" = \"deny\"\n\"~/x/\" = \"read\"\n"), "the table has the same twice"},
		"kcodex's name":      {user("default_permissions = \":mine\"\n[permissions.\":mine\"]\n"), "begins with a colon is kcodex's own"},

		"the old way":        {user("model = \"m\"\nsandbox_mode = \"read-only\"\n"), "home/config.toml:2: sandbox_mode is how Codex said it once. kcodex does not read it, and would go on as if it were not there. In its place, write:\n\ndefault_permissions = \":read-only\"\n"},
		"the old way, folds": {user("[sandbox_workspace_write]\nnetwork_access = true\n"), "default_permissions = \":read-only\"\n"},
		"the old way, more":  {user("sandbox_mode = \"workspace-write\"\n[sandbox_workspace_write]\nwritable_roots = [\"/data\"]\nnetwork_access = true\nexclude_slash_tmp = true\nexclude_tmpdir_env_var = false\n"), "default_permissions = \"mine\"\n\n[permissions.mine]\nextends = \":workspace\"\n\n[permissions.mine.filesystem]\n\":slash_tmp\" = \"read\"\n\"/data\" = \"write\"\n\n[permissions.mine.network]\nenabled = true\n"},
		"the old way, wrong": {user("sandbox_mode = \"readonly\"\n"), "as if it were not there"},
	} {
		t.Run(name, func(t *testing.T) {
			o, tmp := said(t, tt.files)
			_, _, err := picked(o, "")
			if err == nil || !strings.Contains(strings.ReplaceAll(err.Error(), tmp+"/", ""), tt.says) {
				t.Errorf("%v\nwant %s", err, tt.says)
			}
		})
	}
}
