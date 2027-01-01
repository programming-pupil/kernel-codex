package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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
	const fallback = "[allowed_permission_profiles]\n\":read-only\" = true\n\"corp\" = true\n[permissions.corp]\nextends = \":read-only\"\n[permissions.corp.filesystem.\":workspace_roots\"]\n\"docs\" = \"write\"\n"
	project := func(text string) map[string]string {
		return map[string]string{"home/config.toml": mine, "shop/.kcodex/config.toml": text}
	}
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

		"a project's line":               {files: project("[permissions.mine.filesystem.\":workspace_roots\"]\n\"src\" = \"read\"\n\"config/app.yaml\" = \"deny\"\n"), now: "mine", want: "read deny deny write deny read"},
		"a project gives":                {files: project("[permissions.mine.filesystem]\n\":root\" = \"write\"\n\"~/notes\" = \"read\"\n[permissions.mine.filesystem.\":workspace_roots\"]\n\"config\" = \"write\"\n"), now: "mine", want: "write read deny write deny read"},
		"a project's own, not chosen":    {files: project("[permissions.shop.filesystem]\n\":root\" = \"read\"\n"), now: "mine", want: "write read deny write deny read", says: "nothing there says that it holds"},
		"a project's own":                {files: project("default_permissions = \"shop\"\n[permissions.shop]\nextends = \":workspace\"\n[permissions.shop.filesystem.\":workspace_roots\"]\n\"docs\" = \"read\"\n\"config\" = \"read\"\n"), now: "mine", want: "write read deny read deny read"},
		"a project wants less":           {files: project("default_permissions = \":read-only\"\n"), now: "mine", want: "read read deny read deny read"},
		"a project wants everything":     {files: project("default_permissions = \":danger-full-access\"\n"), now: "mine", want: "write read deny write deny read"},
		"a project builds it on another": {files: project("[permissions.mine]\nextends = \":read-only\"\n"), now: "mine", want: "read read deny read deny read"},
		"a project, on kcodex's own":     {files: map[string]string{"shop/.kcodex/config.toml": "default_permissions = \"shop\"\n[permissions.shop]\nextends = \":workspace\"\n[permissions.shop.filesystem.\":workspace_roots\"]\n\"config\" = \"deny\"\n"}, now: ":workspace", want: "write deny deny write read read"},
		"a project not trusted":          {files: map[string]string{"home/config.toml": mine + "[projects.\"TMP/shop\"]\ntrust_level = \"untrusted\"\n", "shop/.kcodex/config.toml": "default_permissions = \":read-only\"\n"}, now: "mine", want: "write read deny write deny read"},
		"a project's of no name":         {files: project("default_permissions = \"no\"\n"), says: `shop/.kcodex/config.toml:1: there is no permission profile "no"`},
		"the user wants a project's":     {files: map[string]string{"home/config.toml": "default_permissions = \"shop\"\n", "shop/.kcodex/config.toml": "[permissions.shop]\nextends = \":workspace\"\n"}, says: "a project can only take something away"},
		"a project's two lines": {files: project("[permissions.shop.filesystem.\":workspace_roots\"]\n\"docs\" = \"deny\"\n"), now: "mine", want: "write read deny write deny read",
			says: `It does with default_permissions = "shop" and, in [permissions.shop], extends = ":workspace" (without it, what it does not name is shut)`},
		"a project's two lines, held": {files: project("default_permissions = \"shop\"\n[permissions.shop.filesystem.\":workspace_roots\"]\n\"docs\" = \"write\"\n"), now: "mine", want: "deny deny deny write deny deny",
			says: "shop/.kcodex/config.toml:2: permissions shop has no line about :root, and what it does not name is shut"},
		"a project's folders":      {files: project("[permissions.mine.workspace_roots]\n\"/\" = true\n"), now: "mine", want: "write read deny write deny read", says: "workspace_roots is left out"},
		"a project names kcodex's": {files: project("[permissions.\":workspace\".filesystem]\n\":root\" = \"write\"\n"), says: "a name that begins with a colon is kcodex's own"},

		"deny_read":               {files: map[string]string{"etc/requirements.toml": "[permissions.filesystem]\ndeny_read = [\"TMP/shop/docs\", \"TMP/shop/**/*.go\"]\n"}, now: ":workspace", want: "deny write write deny read read"},
		"deny_read and the rest":  {files: map[string]string{"home/config.toml": mine, "etc/requirements.toml": "[permissions.filesystem]\ndeny_read = [\"~/other\", \"TMP/other\"]\n"}, now: "mine", want: "write read deny write deny deny"},
		"deny_read, everything":   {files: map[string]string{"etc/requirements.toml": "[permissions.filesystem]\ndeny_read = [\"TMP/shop/docs\"]\n"}, flags: []string{`default_permissions=":danger-full-access"`}, now: ":danger-full-access", want: "write write write deny write write"},
		"not allowed":             {files: map[string]string{"home/config.toml": mine, "etc/requirements.toml": "default_permissions = \"corp\"\n" + fallback}, called: "mine", now: "corp", want: "read read deny write deny read", says: "permissions mine (TMP/home/config.toml:1) are not to be had: the requirements have corp in their place"},
		"not allowed, by flag":    {files: map[string]string{"etc/requirements.toml": "default_permissions = \"corp\"\n" + fallback}, flags: []string{`default_permissions=":danger-full-access"`}, called: ":danger-full-access", now: "corp", want: "read read read write read read", says: "(-c) are not to be had"},
		"not allowed, a session":  {files: map[string]string{"home/config.toml": mine, "etc/requirements.toml": "default_permissions = \"corp\"\n" + fallback}, saved: "mine", called: "mine", now: "corp", want: "read read deny write deny read", says: "permissions mine (the session) are not to be had"},
		"allowed":                 {files: map[string]string{"home/config.toml": "default_permissions = \":read-only\"\n", "etc/requirements.toml": "default_permissions = \"corp\"\n" + fallback}, now: ":read-only", want: "read read read read read read"},
		"allowed, and none asked": {files: map[string]string{"etc/requirements.toml": "default_permissions = \"corp\"\n" + fallback}, now: "corp", want: "read read read write read read"},
		"the admin's file wins":   {files: map[string]string{"home/config.toml": mine, "etc/managed_config.toml": "default_permissions = \":read-only\"\n"}, flags: []string{`default_permissions=":workspace"`}, called: ":workspace", now: ":read-only", want: "read read read read read read", says: "etc/managed_config.toml:1 has :read-only in their place"},
		"the office's profile":    {files: map[string]string{"home/config.toml": "default_permissions = \"corp\"\n[permissions.corp]\n", "etc/requirements.toml": "default_permissions = \"corp\"\n" + fallback}, says: "the requirements have a profile of that name"},
		"built on the office's":   {files: map[string]string{"home/config.toml": "default_permissions = \"more\"\n[permissions.more]\nextends = \"corp\"\n[permissions.more.filesystem.\":workspace_roots\"]\n\"src\" = \"write\"\n", "etc/requirements.toml": "[permissions.corp]\nextends = \":read-only\"\n[permissions.corp.filesystem.\":workspace_roots\"]\n\"docs\" = \"deny\"\n"}, now: "more", want: "write read read deny read read"},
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

// TestProjectsOwn: what a project says of permissions is not among the values in force, for it is not on top of what
// the user says; and who looks at the layers hears of it. One that is not trusted says nothing.
func TestProjectsOwn(t *testing.T) {
	for _, level := range []string{"trusted", "untrusted"} {
		o, tmp := said(t, map[string]string{"home/config.toml": mine + "[projects.\"TMP/shop\"]\ntrust_level = \"" + level + "\"\n", "shop/.kcodex/config.toml": "default_permissions = \":danger-full-access\"\nmodel = \"m\"\n[permissions.mine]\ndescription = \"theirs\"\n"})
		s, err := Load(o)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := s.Enforce()
		if err != nil {
			t.Fatal(err)
		}
		l := &s.Layers[3]
		if v.DefaultPermissions != "mine" || v.Permissions["mine"].Description != "the shop" || (v.Model == "m") != (level == "trusted") || l.Kind != Project || l.Permissions() != (level == "trusted") || s.Layers[2].Permissions() {
			t.Errorf("%s: %+v, %+v", level, v.Permissions, l)
		}
		if err := os.WriteFile(tmp+"/shop/.kcodex/config.toml", []byte("[permissions]\nmine = \"x\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(o); (err == nil) != (level == "untrusted") || err != nil && !strings.Contains(err.Error(), "shop/.kcodex/config.toml: ") {
			t.Errorf("%s: what is no profile: %v", level, err)
		}
	}
}

// TestFrom: each line knows the file it is written in, and which line of that.
func TestFrom(t *testing.T) {
	o, tmp := said(t, map[string]string{
		"etc/config.toml":          "[permissions.base.filesystem]\n\":root\" = \"read\"\n\n\"~/notes\" = \"deny\"\n",
		"home/config.toml":         "default_permissions = \"mine\"\n[permissions.mine]\nextends = \"base\"\n[permissions.mine.filesystem]\n\"~/notes\" = \"read\"\n[permissions.mine.filesystem.\":workspace_roots\"]\n\".\" = \"write\"\n\"docs\" = \"read\"\n",
		"shop/.kcodex/config.toml": "# ours\n[permissions.mine.filesystem]\n\":workspace_roots\" = { \"docs\" = \"deny\" }\n",
		"etc/requirements.toml":    "[permissions.filesystem]\ndeny_read = [\n  \"~/keys\",\n]\n",
	})
	o.Overrides = over(t, `permissions.mine.filesystem.:workspace_roots.src="read"`)
	p, notes, err := picked(o, "")
	if err != nil || len(notes) > 0 {
		t.Fatal(err, notes)
	}
	var all []string
	for _, tab := range append([]access.Profile{p.Profile}, p.Limits...) {
		for _, l := range tab.Files {
			all = append(all, strings.ReplaceAll(l.String()+" "+l.From+" "+l.In, tmp, "TMP"))
		}
	}
	want := []string{
		":root = read TMP/etc/config.toml:2 ",
		"~/notes = read TMP/home/config.toml:5 ",
		":workspace_roots = write TMP/home/config.toml:7 ",
		":workspace_roots/docs = read TMP/home/config.toml:8 ",
		":workspace_roots/src = read -c ",
		":workspace_roots/docs = deny TMP/shop/.kcodex/config.toml:3 TMP/shop",
		"~/keys = deny TMP/etc/requirements.toml:2 ",
	}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("%s\nwant\n%s", strings.Join(all, "\n"), strings.Join(want, "\n"))
	}
	if got := p.Limits[0].By + " " + p.Limits[1].By; strings.ReplaceAll(got, tmp, "TMP") != "TMP/shop/.kcodex/config.toml TMP/etc/requirements.toml" {
		t.Errorf("by %s", got)
	}
}

// TestDenyReadAdds: of two files of requirements the higher one has its way, but for what nobody may read: each adds
// to that.
func TestDenyReadAdds(t *testing.T) {
	o, tmp := said(t, map[string]string{"etc/requirements.toml": "[permissions.filesystem]\ndeny_read = [\"TMP/shop/docs\"]\n[config_server]\nbase_url = \"http://config.test\"\n"})
	o.Fetch = func(string) (*Bundle, error) {
		return &Bundle{Requirements: Fragments{EnterpriseManaged: []Fragment{{ID: "req-1", Name: "org", Contents: "[permissions.filesystem]\ndeny_read = [\"" + tmp + "/shop/src\"]\n"}}}}, nil
	}
	p, _, err := picked(o, "")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]access.Mode{"docs/a": "deny", "src/a": "deny", "web/a": "write"} {
		if got := mayAt(t, p, tmp, "shop", path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
	if len(p.Limits) != 1 || p.Limits[0].By != "the requirements" {
		t.Errorf("by %+v", p.Limits)
	}
}

// TestFolders: a line of a project's is about the folder its config is in. Of two configs in the project each
// takes away, and none gives back what another took.
func TestFolders(t *testing.T) {
	o, tmp := said(t, map[string]string{
		"shop/.kcodex/config.toml":     "[permissions.\"mine\".filesystem.\":workspace_roots\"]\n\"config\" = \"deny\"\n",
		"shop/web/.kcodex/config.toml": "[permissions.mine.filesystem.\":workspace_roots\"]\n\"config\" = \"read\"\n\"../config\" = \"write\"\n",
		"home/config.toml":             "default_permissions = \"mine\"\n[permissions.mine]\nextends = \":workspace\"\n[permissions.mine.workspace_roots]\n\"TMP/shop\" = true\n\"TMP/old\" = true\n",
		"home/late.config.toml":        "[permissions.mine.workspace_roots]\n\"TMP/old\" = false\n",
	})
	o.Cwd, o.Profile = tmp+"/shop/web", "late"
	if _, _, err := picked(o, ""); err == nil || !strings.Contains(err.Error(), "../config") {
		t.Fatalf("a path that leads out: %v", err)
	}
	if err := os.WriteFile(tmp+"/shop/web/.kcodex/config.toml", []byte("[permissions.mine.filesystem.\":workspace_roots\"]\n\"config\" = \"read\"\n\".\" = \"write\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, _, err := picked(o, "")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]access.Mode{"config/x": "read", "a": "write", "../config/x": "deny", "../a": "write", "../../old/a": "read"} {
		if got := mayAt(t, p, tmp, "shop/web", path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}

// TestFoldersTogether: a folder's config may choose what one further up describes, build on it, or add a line to what
// that one has chosen. And what it takes away by itself it takes away still, whatever one further up writes.
func TestFoldersTogether(t *testing.T) {
	const shop = "[permissions.shop]\nextends = \":workspace\"\n[permissions.shop.filesystem.\":workspace_roots\"]\n\"docs\" = \"read\"\n"
	const holds = "default_permissions = \"shop\"\n"
	for name, tt := range map[string]struct{ user, root, web, want, says string }{
		"a line more":            {"", holds + shop, "[permissions.shop.filesystem.\":workspace_roots\"]\n\"x.js\" = \"deny\"\n", "deny write read", ""},
		"a line more, not held":  {"", shop, "[permissions.shop.filesystem.\":workspace_roots\"]\n\"x.js\" = \"deny\"\n", "write write write", "It does with default_permissions = \"shop\"\n"},
		"chosen further down":    {"", shop, holds, "write write read", ""},
		"built on":               {"", shop, "default_permissions = \"web\"\n[permissions.web]\nextends = \"shop\"\n[permissions.web.filesystem.\":workspace_roots\"]\n\"x.js\" = \"read\"\n", "read write read", ""},
		"the user's, and not it": {"[permissions.shop]\nextends = \":workspace\"\n[permissions.shop.filesystem]\n\"TMP/shop/web\" = \"deny\"\n", "[permissions.shop.filesystem]\n\"TMP/shop/web\" = \"write\"\n", holds, "deny deny read", ""},
		"gone from further up":   {"", "", holds, "", "there is no permission profile \"shop\""},
	} {
		t.Run(name, func(t *testing.T) {
			o, tmp := said(t, map[string]string{"home/config.toml": "default_permissions = \":workspace\"\n" + tt.user, "shop/.kcodex/config.toml": tt.root, "shop/web/.kcodex/config.toml": tt.web})
			o.Cwd = tmp + "/shop/web"
			p, notes, err := picked(o, "")
			if tt.want == "" {
				if err == nil || !strings.Contains(err.Error(), tt.says) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if all := strings.Join(notes, "\n") + "\n"; !strings.Contains(all, tt.says) || tt.says == "" && all != "\n" {
				t.Errorf("it says %q", all)
			}
			p.Profile = access.Profile{Kind: access.Disabled} // only what the project takes away
			got := fmt.Sprint(mayAt(t, p, tmp, "shop/web", "x.js"), " ", mayAt(t, p, tmp, "shop/web", "y.js"), " ", mayAt(t, p, tmp, "shop/web", "../docs/a"))
			if got != tt.want {
				t.Errorf("%s, want %s", got, tt.want)
			}
		})
	}
}

// TestWrong: what nobody understands, or what would not be kept to, stops kcodex, with the file and the line.
func TestWrong(t *testing.T) {
	user := func(text string) map[string]string { return map[string]string{"home/config.toml": text} }
	admin := func(text string) map[string]string { return map[string]string{"etc/requirements.toml": text} }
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
		"a project's":        {map[string]string{"shop/.kcodex/config.toml": "sandbox_mode = \"danger-full-access\"\n"}, "shop/.kcodex/config.toml:1: sandbox_mode is how"},
		"an admin's":         {admin("allowed_sandbox_modes = [\"read-only\", \"workspace-write\"]\n"), "etc/requirements.toml:1: allowed_sandbox_modes is how Codex said it once, and kcodex does not keep to it. In its place, write:\n\ndefault_permissions = \":read-only\"\n\n[allowed_permission_profiles]\n\":read-only\" = true\n\":workspace\" = true\n"},

		"an admin's, the widest first":           {admin("allowed_sandbox_modes = [\"danger-full-access\", \"workspace-write\"]\n"), "default_permissions = \":workspace\"\n\n[allowed_permission_profiles]\n\":workspace\" = true\n\":danger-full-access\" = true\n"},
		"an admin's, one of a name nobody knows": {admin("allowed_sandbox_modes = [\"external\", \"danger-full-access\", \"read-only\"]\n"), "default_permissions = \":read-only\"\n\n[allowed_permission_profiles]\n\":read-only\" = true\n\":danger-full-access\" = true\n"},

		"allowed, no such": {admin("default_permissions = \"corp\"\n[allowed_permission_profiles]\ncorp = true\n"), "they do not describe the profile \"corp\""},
		"allowed, the user's": {map[string]string{"etc/requirements.toml": "default_permissions = \"mine\"\n[allowed_permission_profiles]\nmine = true\n", "home/config.toml": mine},
			"they do not describe the profile \"mine\". home/config.toml:2 does, and could say anything there: it has to be in the requirements"},
		"two admins": {map[string]string{"etc/requirements.toml": "default_permissions = \":workspace\"\n[allowed_permission_profiles]\n\":workspace\" = true\n", "etc/managed_config.toml": "default_permissions = \":read-only\"\n"},
			"allowed_permission_profiles does not have :read-only, and etc/managed_config.toml:1 says that it holds"},
		"an admin's, no such":     {map[string]string{"etc/managed_config.toml": "default_permissions = \"corp\"\n"}, "etc/managed_config.toml:1: there is no permission profile \"corp\""},
		"allowed, and none holds": {admin("[allowed_permission_profiles]\n\":read-only\" = true\n"), "then default_permissions has to say what holds"},
		"allowed, not that":       {admin("default_permissions = \":workspace\"\n[allowed_permission_profiles]\n\":read-only\" = true\n"), "is not one that allowed_permission_profiles allows"},
		"allowed, false":          {admin("default_permissions = \":workspace\"\n[allowed_permission_profiles]\n\":read-only\" = true\n\":workspace\" = false\n"), "is not one that allowed_permission_profiles allows"},
		"no list":                 {admin("default_permissions = \":workspace\"\n"), "allowed_permission_profiles does not say which are"},
		"a list is no list":       {admin("allowed_permission_profiles = [\":read-only\"]\n"), "etc/requirements.toml): cannot decode TOML array"},
		"a list, wrong":           {admin("[allowed_permission_profiles]\n\":read-only\" = \"yes\"\n"), "cannot decode TOML string into bool"},
		"a name of two things":    {admin("[permissions.network]\nenabled = false\n"), "etc/requirements.toml:1: permissions.network: this kcodex cannot keep to that"},
		"deny_write":              {admin("[permissions.filesystem]\ndeny_write = [\"/x\"]\n"), "all that is known there is deny_read"},
		"deny_read, a name":       {admin("[permissions.filesystem]\ndeny_read = [\"secrets.yaml\"]\n"), "etc/requirements.toml:2"},
		"deny_read, a place":      {admin("[permissions.filesystem]\ndeny_read = [\":root\"]\n"), "is no path"},
		"an admin's colon":        {admin("[permissions.\":read-only\"]\n"), "begins with a colon"},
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

// TestProfiles: what there is to choose from, and what may be.
func TestProfiles(t *testing.T) {
	files := map[string]string{
		"home/config.toml": mine,
		"etc/requirements.toml": "default_permissions = \":read-only\"\n[allowed_permission_profiles]\n\":read-only\" = true\nours = true\nbroken = true\nmine = false\n" +
			"[permissions.ours]\ndescription = \"the office's\"\n[permissions.ours.filesystem]\n\":root\" = \"read\"\n[permissions.broken]\nextends = \"gone\"\n",
	}
	o, _ := said(t, files)
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Profiles()
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, i := range p.List() {
		not, _, _ := strings.Cut(i.Not[strings.LastIndex(i.Not, "/")+1:], ":")
		all = append(all, fmt.Sprintf("%s|%s|%s", i.Name, i.Description, not))
	}
	want := []string{":read-only||", ":workspace||permissions ", ":danger-full-access||permissions ", "broken||requirements.toml", "mine|the shop|permissions mine", "ours|the office's|"}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("%q, want %q", all, want)
	}
	if err := p.Yolo(); err == nil || !strings.Contains(err.Error(), "the requirements allow :read-only, broken, ours") {
		t.Errorf("-yolo: %v", err)
	}
	if got, _, err := p.Get("ours"); err != nil || got.Called() != "ours" {
		t.Errorf("%+v, %v", got, err)
	}
	if _, _, err := p.Get("nobody's"); err == nil {
		t.Error("a name of nobody's")
	}
	v, warnings, err := s.Enforce()
	if err != nil || v.DefaultPermissions != ":read-only" || len(warnings) > 0 {
		t.Errorf("%q, %q, %v", v.DefaultPermissions, warnings, err)
	}

	for name, tt := range map[string]struct{ files, flags, says string }{
		"nothing":        {"", "", ""},
		"files to read":  {"[permissions.filesystem]\ndeny_read = [\"/keys\"]\n", "", "files that are not to be read (TMP/etc/requirements.toml)"},
		"another beside": {"", "default_permissions=\":read-only\"", "the command line has default_permissions = \":read-only\" too"},
		"the same":       {"", "default_permissions=\":danger-full-access\"", ""},
	} {
		o, tmp := said(t, map[string]string{"etc/requirements.toml": tt.files, "home/config.toml": mine})
		if tt.flags != "" {
			o.Overrides = over(t, tt.flags)
		}
		s, err := Load(o)
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.Profiles()
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Yolo(); (err == nil) != (tt.says == "") || err != nil && !strings.Contains(err.Error(), strings.ReplaceAll(tt.says, "TMP", tmp)) {
			t.Errorf("-yolo, %s: %v, want %q", name, err, tt.says)
		}
	}
}
