package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/shellenv"
)

// policyOf loads o and returns the policy in force.
func policyOf(t *testing.T, o Options) shellenv.Policy {
	t.Helper()
	v, warnings := enforce(t, o)
	if len(warnings) > 0 {
		t.Errorf("warnings: %q", warnings)
	}
	return v.ShellEnvironmentPolicy.Policy()
}

// TestShellEnvironmentPolicy: the policy as config.toml says it, both ways
// to write the filters. Lesson 53.
func TestShellEnvironmentPolicy(t *testing.T) {
	for _, tt := range []struct {
		name, user string
		want       shellenv.Policy
	}{
		{"nothing said: nothing hidden", "", shellenv.Policy{}},
		{"the default excludes are asked for by false", `
[shell_environment_policy]
ignore_default_excludes = false
`, shellenv.Policy{DefaultExcludes: true}},
		{"and true is the default", `
[shell_environment_policy]
ignore_default_excludes = true
`, shellenv.Policy{}},
		{"arrays", `
[shell_environment_policy]
inherit = "core"
exclude = ["AWS_*"]
include_only = ["PATH", "HOME"]
set = { DEMO_MODE = "1" }
`, shellenv.Policy{Inherit: shellenv.Core, Exclude: []string{"AWS_*"}, IncludeOnly: []string{"PATH", "HOME"},
			Set: map[string]string{"DEMO_MODE": "1"}}},
		{"a table", `
[shell_environment_policy.filters]
"AWS_*" = "exclude"
PATH = "include"
HOME = "include"
`, shellenv.Policy{Exclude: []string{"AWS_*"}, IncludeOnly: []string{"HOME", "PATH"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := policyOf(t, adminHome(t, tt.user, "")); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// TestShellEnvironmentPolicyChecked: what is wrong in a layer is an error
// that names it. Lesson 53.
func TestShellEnvironmentPolicyChecked(t *testing.T) {
	const table = "[shell_environment_policy]\n"
	for _, tt := range []struct{ name, user, want string }{
		{"both ways in one layer", table + "exclude = []\nfilters = { PATH = \"include\" }\n",
			"config: shell_environment_policy (user %FILE%): cannot mix `filters` with legacy `exclude` or `include_only`"},
		{"one pattern twice", table + "filters = { \"AWS_*\" = \"exclude\", \"aws_*\" = \"include\" }\n",
			"config: shell_environment_policy (user %FILE%): duplicate shell environment filter `aws_*` ignoring case"},
		{"no such action", table + "filters = { \"AWS_*\" = \"drop\" }\n",
			`config: shell_environment_policy.filters."AWS_*" = "drop" (user %FILE%): want "include" or "exclude"`},
		{"no action", table + "filters = { \"AWS_*\" = \"\" }\n",
			`config: shell_environment_policy.filters."AWS_*" = "" (user %FILE%): want "include" or "exclude"`},
		{"no such start", table + "inherit = \"some\"\n",
			`config: shell_environment_policy.inherit = "some" (user %FILE%): want "all", "core" or "none"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := adminHome(t, tt.user, "")
			s, err := Load(o)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.ReplaceAll(tt.want, "%FILE%", filepath.Join(o.Home, FileName))
			if _, err := s.Values(); err == nil || err.Error() != want {
				t.Errorf("got  %v\nwant %s", err, want)
			}
		})
	}
	// Codex reads experimental_use_profile, and nothing uses it: kcodex
	// says it does not know it.
	s, err := Load(adminHome(t, table+"experimental_use_profile = true\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	if u := s.Unknown(); len(u) != 1 || KeyPath(u[0].Path) != "shell_environment_policy.experimental_use_profile" {
		t.Errorf("unknown: %+v", u)
	}
}

// TestShellEnvironmentMerge: layers lowest first, and what is in force.
// Lesson 53.
func TestShellEnvironmentMerge(t *testing.T) {
	for _, tt := range []struct {
		name   string
		layers []string
		want   string
	}{
		{"an array replaces the one below, whole",
			[]string{`exclude = ["AWS_*", "DEMO_*"]`, `exclude = ["CORP_*"]`},
			`exclude = ["CORP_*"]`},
		{"one array leaves the other alone",
			[]string{`exclude = ["AWS_*"]`, `include_only = ["PATH"]`},
			"exclude = [\"AWS_*\"]\ninclude_only = [\"PATH\"]"},
		{"a table adds a pattern, and changes one",
			[]string{`filters = { "AWS_*" = "exclude", "DEMO_*" = "exclude" }`, `filters = { "DEMO_*" = "include", PATH = "include" }`},
			`filters = { "AWS_*" = "exclude", "DEMO_*" = "include", PATH = "include" }`},
		{"a pattern in another case is the same one, written as the higher layer wrote it",
			[]string{`filters = { "AWS_*" = "exclude" }`, `filters = { "aws_*" = "include" }`},
			`filters = { "aws_*" = "include" }`},
		{"a table drops the arrays below",
			[]string{"exclude = [\"AWS_*\"]\ninclude_only = [\"PATH\"]\ninherit = \"core\"", `filters = { "CORP_*" = "exclude" }`},
			"inherit = \"core\"\nfilters = { \"CORP_*\" = \"exclude\" }"},
		{"an array, an empty one too, drops the table below",
			[]string{`filters = { "*TOKEN*" = "exclude" }`, `exclude = []`},
			`exclude = []`},
		{"and what a layer in between dropped stays dropped",
			[]string{`exclude = ["A"]`, `filters = { B = "exclude" }`, `include_only = ["C"]`},
			`include_only = ["C"]`},
		{"a layer that says nothing of filters drops none",
			[]string{`filters = { "*TOKEN*" = "exclude" }`, `set = { X = "1" }`},
			"filters = { \"*TOKEN*\" = \"exclude\" }\nset = { X = \"1\" }"},
		{"set merges name by name, and names have a case",
			[]string{`set = { X = "1", Y = "1" }`, `set = { x = "2", Y = "2" }`},
			`set = { X = "1", x = "2", Y = "2" }`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Stack{}
			var before []map[string]any
			for i, text := range tt.layers {
				l := Layer{Kind: Kind(i), Values: parse(t, "[shell_environment_policy]\n"+text)}
				s.Layers = append(s.Layers, l)
				before = append(before, deepCopy(l.Values))
			}
			got := s.Effective()
			if want := parse(t, "[shell_environment_policy]\n"+tt.want); !reflect.DeepEqual(got, want) {
				t.Errorf("got  %s\nwant %s", Format(got), Format(want))
			}
			// Each value in force has the layer it is from.
			n := 0
			walk(got, nil, func([]string, any) { n++ })
			if o := s.Origins(); len(o) != n {
				t.Errorf("%d values in force, %d with an origin", n, len(o))
			}
			for i, l := range s.Layers {
				if !reflect.DeepEqual(l.Values, before[i]) {
					t.Errorf("merging changed layer %d: %s", i, Format(l.Values))
				}
			}
		})
	}
	// The same keys anywhere else are nothing special.
	base := parse(t, "[other]\nexclude = [\"A\"]\n[filters]\n\"AWS_*\" = 1\n")
	Merge(base, parse(t, "[other]\nfilters = { B = 1 }\n[filters]\n\"aws_*\" = 2\n"))
	if want := parse(t, "[other]\nexclude = [\"A\"]\nfilters = { B = 1 }\n[filters]\n\"AWS_*\" = 1\n\"aws_*\" = 2\n"); !reflect.DeepEqual(base, want) {
		t.Errorf("got  %s\nwant %s", Format(base), Format(want))
	}
}

// TestShellEnvironmentProject: a project the user trusts can take the
// user's filters out of force, with an empty array; one the user does not
// trust cannot. The admin's managed file is above both. Lesson 53.
func TestShellEnvironmentProject(t *testing.T) {
	const filters = "[shell_environment_policy.filters]\n\"*TOKEN*\" = \"exclude\"\n"
	hidden := shellenv.Policy{Exclude: []string{"*TOKEN*"}}
	r := newRepo(t)
	write(t, filepath.Join(r.root, ProjectDir), FileName, "[shell_environment_policy]\nexclude = []\n")
	policy := func() shellenv.Policy {
		v, err := r.load(r.root).Values()
		if err != nil {
			t.Fatal(err)
		}
		return v.ShellEnvironmentPolicy.Policy()
	}
	r.user(filters)
	if got := policy(); !reflect.DeepEqual(got, hidden) {
		t.Errorf("not trusted: %+v", got)
	}
	r.user(trusted + filters)
	if got := policy(); len(got.Exclude) != 0 {
		t.Errorf("trusted: %+v", got)
	}
	write(t, filepath.Dir(r.system), ManagedName, filters)
	if got := policy(); !reflect.DeepEqual(got, hidden) {
		t.Errorf("managed: %+v", got)
	}
}

// TestShellEnvironmentWrite: a filter written to the user's file is
// checked with what is there, and a warning says if a layer above takes it
// out of force. Lesson 53.
func TestShellEnvironmentWrite(t *testing.T) {
	filter := func(pattern string) Edit {
		return Edit{[]string{shellEnvironmentKey, filtersKey, pattern}, "exclude"}
	}
	o := adminHome(t, "[shell_environment_policy]\nexclude = [\"AWS_*\"]\n", "")
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write("", filter("DEMO_*")); err == nil || !strings.Contains(err.Error(), "cannot mix `filters`") {
		t.Errorf("both ways: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(o.Home, FileName)); strings.Contains(string(b), "DEMO") {
		t.Errorf("it is written all the same: %s", b)
	}

	project := filepath.Join(ProjectDir, FileName)
	for _, tt := range []struct{ name, project, warn string }{
		{"the project writes them the other way", "exclude = [\"CORP_*\"]\n", "has shell environment filters that replace it"},
		{"the project has the pattern in another case", "filters = { \"demo_*\" = \"include\" }\n", "has shell environment filters that replace it"},
		{"the project has the pattern", "filters = { \"DEMO_*\" = \"include\" }\n", `= "include": that is in force`},
		{"the project has another pattern", "filters = { \"CORP_*\" = \"exclude\" }\n", ""},
		{"the project has no filters", "inherit = \"core\"\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newRepo(t)
			r.user(trusted)
			write(t, r.root, project, "[shell_environment_policy]\n"+tt.project)
			w, err := r.load(r.root).Write("", filter("DEMO_*"))
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(w.Warnings, "\n")
			if (tt.warn == "") != (got == "") || !strings.Contains(got, tt.warn) {
				t.Errorf("warnings %q, want %q", got, tt.warn)
			}
		})
	}
}
