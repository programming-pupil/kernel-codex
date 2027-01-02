package access_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/access"
)

func read(t *testing.T, text string) ([]access.Line, []string, error) {
	t.Helper()
	var table map[string]any
	if err := toml.Unmarshal([]byte(text), &table); err != nil {
		t.Fatal(err)
	}
	return access.ReadFiles(table)
}

// TestReadFiles: a table as it stands in a file, and what each line of it is about.
func TestReadFiles(t *testing.T) {
	lines, notes, err := read(t, `
":root" = "read"
"~/notes/" = "none"
"~/notes/open/**" = "write"
"/srv/*.key" = "deny"
":minimal" = "read"
":later" = "read"
glob_scan_max_depth = 3
[":workspace_roots"]
"." = "write"
"./docs/" = "read"
"config/**/*.yaml" = "deny"
"dist/**" = "deny"
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range lines {
		got = append(got, l.String())
	}
	want := []string{"/srv/*.key = deny", ":minimal = read", ":root = read", ":workspace_roots = write", ":workspace_roots/docs = read",
		":workspace_roots/config/**/*.yaml = deny", ":workspace_roots/dist = deny", "~/notes = deny", "~/notes/open = write"}
	if !slices.Equal(got, want) {
		t.Errorf("lines\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(notes) != 2 || !strings.Contains(notes[0], ":later = read is left out") || !strings.Contains(notes[1], "glob_scan_max_depth") {
		t.Errorf("notes %q", notes)
	}
	if err := (access.Profile{Files: lines}).Check(); err != nil {
		t.Errorf("what was read does not pass: %v", err)
	}
	for _, l := range lines {
		if sub, g, err := l.Split(); err != nil || (g != nil) != strings.Contains(l.Sub, "*") || strings.Contains(sub, "*") {
			t.Errorf("%s: %q, %v, %v", l, sub, g, err)
		}
	}
}

// TestReadFilesWrong: one wrong line, and there is no table. What is said names the line.
func TestReadFilesWrong(t *testing.T) {
	for text, want := range map[string]string{
		`"docs" = "read"`:                                       `docs: where is that?`,
		`":root" = "readonly"`:                                  `:root: readonly is no access: it is deny, read or write`,
		`":root" = true`:                                        `:root: true is no access`,
		`":later" = "deny"`:                                     `:later: this kcodex does not know the name, and will not go on`,
		"[\":workspace_roots\"]\n\"../x\" = \"deny\"":           `"../x" is not below :workspace_roots`,
		"[\":workspace_roots\"]\n\"/etc\" = \"deny\"":           `"/etc" is not below`,
		"[\":workspace_roots\"]\n\"~/x\" = \"deny\"":            `"~/x" is not below`,
		"[\":workspace_roots\"]\n\"*.env\" = \"read\"":          `a pattern can only deny`,
		"[\":workspace_roots\"]\n\"**/[a-c.env\" = \"deny\"":    `a [ without its ]`,
		"[\":workspace_roots\"]\n\"**/{a,b.env\" = \"deny\"":    `a { without its }`,
		"[\":workspace_roots\"]\n\"**/{a,{b,c}}\" = \"deny\"":   `a { inside a {`,
		"[\":workspace_roots\"]\n'**/a\\' = \"deny\"":           `nothing behind the \ at the end`,
		"[\":tmpdir\"]\n\"x\" = \"deny\"":                       `nothing can stand below :tmpdir`,
		`":minimal" = "deny"`:                                   `no program starts without it`,
		`"/srv/../etc" = "deny"`:                                `it has .. in it`,
		"[\"/srv/*.key\"]\n\"x\" = \"deny\"":                    `a pattern, and something below it`,
		"\":root\" = \"read\"\n\"a\" = \"deny\"\nb = \"write\"": "a: where is that?",
	} {
		lines, _, err := read(t, text)
		if err == nil || lines != nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\n%v, %v; want %q", text, lines, err, want)
		}
	}
	// All that is wrong is said at once.
	if _, _, err := read(t, "\"a\" = \"deny\"\nb = \"write\""); err == nil || strings.Count(err.Error(), "\n") != 1 {
		t.Errorf("%v", err)
	}
	if lines, notes, err := read(t, ""); err != nil || lines != nil || len(notes) != 1 {
		t.Errorf("an empty table: %v, %q, %v", lines, notes, err)
	}
	for _, p := range []access.Profile{{Kind: "loose"}, {Files: []access.Line{{At: "docs", Mode: access.Read}}}, {Files: []access.Line{{At: access.Root}}},
		{Files: []access.Line{{At: access.Workspace, Sub: "*.env", Mode: access.Write}}}} {
		if p.Check() == nil {
			t.Errorf("%v passes", p)
		}
	}
	if err := access.Default().Check(); err != nil {
		t.Error(err)
	}
}

// TestSameName: what a disk may take for one name. Each was tried on APFS, as macOS sets it up, and is
// one file there; but for the last two, where it may not be and "better not" is what comes of it.
func TestSameName(t *testing.T) {
	for _, c := range [][2]string{
		{".git", ".GIT"}, {"straße", "STRASSE"}, {"config", "con\ufb01g"}, {"secrets", "\u017fecrets"}, {"key", "\u212aey"},
		{"café", "cafe\u0301"}, {"\u0130x", "i\u0307x"}, {"한", "\u1112\u1161\u11ab"}, {"Σας", "ΣΑΣ"},
		{".git", ".g\u200cit"}, // one file on the disks macOS had before APFS
		{"café", "cafo\u0301"}, // two: which letter is in é takes a table to know
	} {
		if !access.SameName(c[0], c[1]) || !access.SameName(c[1], c[0]) {
			t.Errorf("%+q and %+q: two names", c[0], c[1])
		}
	}
	for _, c := range [][2]string{{"a", "b"}, {"docs", "doc"}, {".git", "git"}, {"café", "cafe"}, {"日记", "笔记"}, {"café", "cafè"}, {"", "a"}} {
		if access.SameName(c[0], c[1]) || access.SameName(c[1], c[0]) {
			t.Errorf("%+q and %+q: one name", c[0], c[1])
		}
	}
}

func TestGlob(t *testing.T) {
	for _, c := range []struct {
		glob     string
		yes, not []string
	}{
		{"**/*.env", []string{".env", "a/.env", "a/b/prod.ENV", "x.env/inside"}, []string{"env", "a.envx", ".env.local"}},
		{"**/secrets", []string{"secrets", "a/secrets/b/c"}, []string{"a/secret", "secrets2"}},
		{"a/**/z", []string{"a/z", "a/b/c/z"}, []string{"z", "b/a/z"}},
		{"*.{pem,key}", []string{"a.pem", "a.key"}, []string{"a.kex", "a/b.pem"}},
		{"app/[id]/x", []string{"app/i/x", "app/[id]/x", "app/D/x"}, []string{"app/e/x"}},
		{"[!a-c]1", []string{"d1"}, []string{"a1", "B1", "1"}},
		{"[]x]", []string{"]", "x"}, []string{"y"}},
		{`\*`, []string{"*"}, []string{"a"}},
		{`\{a\}`, []string{"{a}"}, []string{"a"}},
		{"café*", []string{"cafe\u0301.txt", "CAFÉ"}, []string{"cafe.txt"}},
		{"con?ig", []string{"config", "conf\u0323ig"}, []string{"conig"}},
		{"stra\u00dfe", []string{"strasse", "STRASSE"}, []string{"strase"}},
		{"a**b", []string{"ab", "axxb"}, []string{"a/b"}},
	} {
		g, err := access.NewGlob(c.glob)
		if err != nil {
			t.Fatal(err)
		}
		steps := func(path string) (all []access.Step) {
			for name := range strings.SplitSeq(path, "/") {
				all = append(all, access.Step{Name: name})
			}
			return all
		}
		for _, p := range c.yes {
			if !g.Match(steps(p)) {
				t.Errorf("%s does not fit %+q", c.glob, p)
			}
		}
		for _, p := range c.not {
			if g.Match(steps(p)) {
				t.Errorf("%s fits %+q", c.glob, p)
			}
		}
	}
	for _, text := range []string{"a//b", "./a", "a/..", "[", "{"} {
		if _, err := access.NewGlob(text); err == nil {
			t.Errorf("%q passes", text)
		}
	}
	// The name the disk has goes as well as the one that was asked for.
	g, _ := access.NewGlob("*.env")
	if !g.Match([]access.Step{{Name: "x", Also: []string{"prod.env"}}}) {
		t.Error("Also is passed over")
	}
}

// TestGlobInTime: a pattern with many a * in it is not tried in each way there is, and one that stands for very
// many is none.
func TestGlobInTime(t *testing.T) {
	var steps []access.Step
	for range 24 {
		steps = append(steps, access.Step{Name: "a"})
	}
	steps = append(steps, access.Step{Name: strings.Repeat("a", 60)})
	for _, glob := range []string{"**/" + strings.Repeat("*a", 20) + "b", strings.Repeat("**/a/", 12) + "b", strings.Repeat("**/*a*/", 12) + "b"} {
		g, err := access.NewGlob(glob)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan bool, 1)
		go func() { done <- g.Match(steps) }()
		select {
		case yes := <-done:
			if yes {
				t.Errorf("%s fits", glob)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s takes more than 20 s", glob)
		}
	}
	if _, err := access.NewGlob(strings.Repeat("{a,b}", 9)); err != nil { // 512
		t.Error(err)
	}
	for _, glob := range []string{strings.Repeat("{a,b}", 16), strings.Repeat("{a,b}", 400), "{" + strings.Repeat("a,", 1000) + "a}"} {
		if _, err := access.NewGlob(glob); err == nil || !strings.Contains(err.Error(), "more than 1000") {
			t.Errorf("%.30s…: %v", glob, err)
		}
	}
}

// TestVerdict: who says so, and whether anybody can overrule it.
func TestVerdict(t *testing.T) {
	d := disk{work + "/docs/a.md", work + "/.git/config"}
	entries := table(t, d, ":root = read", ". = write", "docs = read", "config = deny", "**/*.env = deny")
	for _, c := range []struct {
		path  string
		what  access.Mode
		ok    bool
		final bool
		line  string
		kept  string
	}{
		{"src/a.go", access.Write, true, false, ":workspace_roots = write", ""},
		{"docs/a.md", access.Write, false, false, ":workspace_roots/docs = read", ""},
		{"config/x", access.Read, false, true, ":workspace_roots/config = deny", ""},
		{"docs/.env", access.Write, false, true, ":workspace_roots/**/*.env = deny", ""},
		{".git/config", access.Write, false, false, ":workspace_roots = write", ".git"},
		{".git/config", access.Read, true, false, ":workspace_roots = write", ""},
	} {
		v := access.Judge(entries, d.at(work+"/"+c.path), c.what)
		if v.OK != c.ok || v.Final() != c.final || v.Line.String() != c.line || v.Kept != c.kept || v.Nothing {
			t.Errorf("%s %s: %+v", c.what, c.path, v)
		}
	}
	if v := access.Judge(nil, d.at("/etc"), access.Read); v.OK || !v.Nothing || !v.Final() {
		t.Errorf("no table: %+v", v)
	}
	// .git is a file here, and says that the repository is in store.
	kept := entry(t, d, access.Line{At: work + "/store", Mode: access.Read})
	kept.Kept = ".git"
	for _, c := range []struct {
		more string
		what access.Mode
		ok   bool
		line string
	}{
		{"", access.Write, false, ":workspace_roots = write"},
		{"", access.Read, true, ":workspace_roots = write"},
		{"store = write", access.Write, true, ":workspace_roots/store = write"},
		{"store/x = write", access.Write, true, ":workspace_roots/store/x = write"},
		{". = deny", access.Read, false, ":workspace_roots = deny"}, // it gives nothing
		{". = deny", access.Write, false, ":workspace_roots = deny"},
	} {
		all := append(slices.Clone(entries), kept)
		if c.more != "" {
			all = append(all, table(t, d, c.more)...)
		}
		v := access.Judge(all, d.at(work+"/store/x/config"), c.what)
		if v.OK != c.ok || v.Line.String() != c.line || (v.Kept == ".git") != (!c.ok && c.line == ":workspace_roots = write") {
			t.Errorf("%q, %s: %+v", c.more, c.what, v)
		}
	}
	opens := access.Opens(append(entries, table(t, d, "config/open = read", "src = read")...))
	if len(opens) != 1 || opens[0][0].Sub != "config" || opens[0][1].Sub != "config/open" {
		t.Errorf("opens %v", opens)
	}
}

// TestBut: who is told that a folder is denied is told too what in it is not, or they never ask for that.
func TestBut(t *testing.T) {
	d := disk{work + "/config/app.yaml", work + "/config/key", work + "/web/x"}
	all := table(t, d, ". = write", "config = deny", "config/app.yaml = read", "web = read", "**/*.env = deny")
	const but = `, but in there ":workspace_roots/config/app.yaml = read"`
	for path, want := range map[string]bool{"config/key": true, "config": true, "config/app.yaml": false, "web/x": false, "web/.env": false} {
		v := access.Judge(all, d.at(work+"/"+path), access.Write)
		if got := strings.Contains(v.Because(), but); got != want || want && !strings.Contains(v.Says(), but+".") {
			t.Errorf("%s: %s", path, v.Says())
		}
	}
	all = append(all, table(t, d, "config/a = read", "config/b = read", "config/c = write", "config/d = read", "config/e = read")...)
	if said := access.Judge(all, d.at(work+"/config/key"), access.Read).Because(); !strings.Contains(said, `config/c = write" and 2 more`) {
		t.Error(said)
	}
	two := access.Says(access.Judge(all, d.at(work+"/config/key"), access.Read), access.Judge(all, d.at(work+"/config/b2"), access.Read))
	if strings.Count(two, "= deny") != 1 || !strings.Contains(two, ". Nor is "+work+"/config/b2. Nobody can be asked") {
		t.Error(two)
	}
}

// TestReadProfile: what stands below permissions.<name>.
func TestReadProfile(t *testing.T) {
	line := func(at string, mode access.Mode) access.Line { return access.Line{At: at, Mode: mode} }
	for _, tt := range []struct {
		p     access.Profile
		shuts bool
	}{
		{access.Profile{}, true}, {access.Profile{Partial: true}, false}, {access.Profile{Kind: access.Disabled}, false}, {access.Default(), false},
		{access.Profile{Files: []access.Line{line(access.Workspace, access.Write)}}, true}, {access.Profile{Files: []access.Line{line("/", access.Read)}}, false},
		{access.Profile{Partial: true, Files: []access.Line{line("/x", access.Read)}}, false}, {access.Profile{Partial: true, Files: []access.Line{line("/x", access.Deny)}}, true},
	} {
		if tt.p.Shuts() != tt.shuts {
			t.Errorf("%+v shuts something: %v", tt.p, tt.p.Shuts())
		}
	}

	p, notes, err := access.ReadProfile("shop", map[string]any{"description": "x", "filesystem": map[string]any{":root": "read"}, "network": map[string]any{"enabled": true}})
	if err != nil || notes != nil || p.Name != "shop" || !p.Network || len(p.Files) != 1 || !p.Holds() {
		t.Errorf("%+v, %q, %v", p, notes, err)
	}
	if p.Offline {
		t.Error("a network that is there is shut")
	}
	for _, tt := range []struct {
		network any
		offline bool
	}{{map[string]any{"enabled": false}, true}, {map[string]any{}, false}} { // not said, somebody may still say yes
		if p, _, err := access.ReadProfile("off", map[string]any{"network": tt.network}); err != nil || p.Network || p.Offline != tt.offline {
			t.Errorf("%v: %+v, %v", tt.network, p, err)
		}
	}
	if p, notes, err := access.ReadProfile("none", nil); err != nil || len(notes) != 1 || len(p.Files) != 0 || !p.Holds() {
		t.Errorf("%+v, %q, %v", p, notes, err)
	}
	for _, bad := range []map[string]any{{"filesytem": map[string]any{}}, {"filesystem": "read"}, {"network": map[string]any{"enabled": "yes"}}, {"network": map[string]any{"domains": true}}, {"extends": ":workspace"}} {
		if _, _, err := access.ReadProfile("bad", bad); err == nil {
			t.Errorf("%v is taken", bad)
		}
	}
}
