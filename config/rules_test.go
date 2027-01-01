package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/remember"
)

// ruleFiles writes files below dir.
func ruleFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// places is what a rule in each place would be: the machine's, the user's, two folders' of a
// project, and the admin's.
func places(t *testing.T, trust, req string) (Options, string) {
	t.Helper()
	o := adminHome(t, "", req)
	tmp := filepath.Dir(o.Home)
	ruleFiles(t, tmp, map[string]string{
		"etc/rules/a.rules":                    `prefix_rule(["df"])`,
		"home/rules/default.rules":             "prefix_rule([\"make\"])\nprefix_rule([\"git\", \"log\"])",
		"home/rules/b.rules":                   `prefix_rule(["git"], "prompt")`,
		"home/rules/notes.txt":                 `no rules`,
		"home/rules/.#default.rules":           `an editor's`,
		"shop/.git/HEAD":                       "",
		"shop/.kcodex/rules/shop.rules":        `prefix_rule(["make", "ship"], "forbidden")`,
		"shop/web/.kcodex/rules/web.rules":     `prefix_rule(["npm", "test"])`,
		"shop/other/.kcodex/rules/other.rules": `prefix_rule(["df"], "forbidden")`,
	})
	o.Cwd = filepath.Join(tmp, "shop", "web")
	if trust != "" {
		root, err := filepath.EvalSymlinks(filepath.Join(tmp, "shop"))
		if err != nil {
			t.Fatal(err)
		}
		ruleFiles(t, o.Home, map[string]string{FileName: "[projects." + quote(root) + "]\ntrust_level = \"" + trust + "\"\n"})
	}
	return o, tmp
}

// fromShown is where the rules are from, as the tests write it.
func fromShown(c CommandRules, tmp string) string {
	real, _ := filepath.EvalSymlinks(tmp)
	var all []string
	for _, f := range c.From {
		s := strings.TrimPrefix(strings.TrimPrefix(f.Path, real+"/"), tmp+"/")
		if f.Disabled != "" {
			s += " (left out)"
		}
		all = append(all, s)
	}
	return strings.Join(all, ", ")
}

func TestCommandRules(t *testing.T) {
	const req = `[rules]
prefix_rules = [
  { pattern = [{ token = "git" }, { any_of = ["push", "send-email"] }], decision = "forbidden", justification = "the office pushes" },
]
`
	const all = "etc/rules/a.rules, home/rules/b.rules, home/rules/default.rules, shop/.kcodex/rules/shop.rules, shop/web/.kcodex/rules/web.rules, etc/requirements.toml"
	for _, tt := range []struct {
		trust, req, from string
		rules            int
	}{
		{"trusted", req, all, 7},
		{"trusted", "", strings.TrimSuffix(all, ", etc/requirements.toml"), 6},
		{"", req, strings.ReplaceAll(strings.ReplaceAll(all, "shop.rules", "shop.rules (left out)"), "web.rules", "web.rules (left out)"), 5},
		{"untrusted", req, strings.ReplaceAll(strings.ReplaceAll(all, "shop.rules", "shop.rules (left out)"), "web.rules", "web.rules (left out)"), 5},
	} {
		o, tmp := places(t, tt.trust, tt.req)
		s, err := Load(o)
		if err != nil {
			t.Fatal(err)
		}
		c, err := s.CommandRules()
		if err != nil {
			t.Fatal(err)
		}
		if got := fromShown(c, tmp); got != tt.from || len(c.Policy.Rules) != tt.rules {
			t.Errorf("trust %q: %d rules from\n%s\nwant %d from\n%s", tt.trust, len(c.Policy.Rules), got, tt.rules, tt.from)
		}
		if got := len(c.Policy.Stops("git push")) > 0 && c.Policy.Stops("git push")[0].Decision == execpolicy.Forbidden; got != (tt.req != "") {
			t.Errorf("trust %q: git push is forbidden: %v", tt.trust, got)
		}
		if tt.req != "" {
			if h := c.Policy.Stops("git push")[0]; h.Why != "the office pushes" || !strings.HasSuffix(h.At, "requirements.toml, [rules] no. 1") {
				t.Errorf("%+v", h)
			}
		}
		if got := len(c.Policy.Stops("make ship")) > 0; got != (tt.trust == "trusted") {
			t.Errorf("trust %q: make ship is forbidden: %v", tt.trust, got)
		}
	}
}

// TestCommandRulesWrong: with one file that cannot be used there are no rules, but an error;
// not if the file is a project's that is not trusted.
func TestCommandRulesWrong(t *testing.T) {
	for _, tt := range []struct {
		name, file, text, want string
	}{
		{"the user's", "home/rules/c.rules", "prefix_rule(", "home/rules/c.rules:1:13: got end of file"},
		{"the machine's", "etc/rules/c.rules", "\nprefix_rule([])", "etc/rules/c.rules:2:12: prefix_rule: pattern:"},
		{"the project's", "shop/.kcodex/rules/c.rules", "x()", "shop/.kcodex/rules/c.rules:1:1: there is no x in a rules file"},
		{"a folder", "home/rules/d.rules/x", "", "home/rules/d.rules is no file"},
		{"allow", "etc/requirements.toml", "[rules]\nprefix_rules = [{ pattern = [{ token = \"git\" }], decision = \"allow\" }]", "requirements: rules.prefix_rules, no. 1 ("},
		{"no decision", "etc/requirements.toml", "[rules]\nprefix_rules = [{ pattern = [{ token = \"git\" }] }]", "it has no decision"},
		{"another decision", "etc/requirements.toml", "[rules]\nprefix_rules = [{ pattern = [{ token = \"git\" }], decision = \"deny\" }]", `there is no decision "deny"`},
		{"no rules", "etc/requirements.toml", "[rules]\n", "has no rule in it"},
		{"no pattern", "etc/requirements.toml", "[rules]\nprefix_rules = [{ decision = \"prompt\" }]", "it has no pattern"},
		{"a word and words", "etc/requirements.toml", "[rules]\nprefix_rules = [{ pattern = [{ token = \"a\", any_of = [\"b\"] }], decision = \"prompt\" }]", "has a token, or any_of, and not both"},
		{"an empty word", "etc/requirements.toml", "[rules]\nprefix_rules = [{ pattern = [{ any_of = [\"b\", \"\"] }], decision = \"prompt\" }]", "there is an empty word"},
		{"misspelt", "etc/requirements.toml", "[rules]\nprefix_rules = [{ pattern = [{ token = \"a\" }], decision = \"prompt\", justfication = \"b\" }]", "there is no key rules.prefix_rules"},
	} {
		for _, trust := range []string{"trusted", "untrusted"} {
			o, tmp := places(t, trust, "")
			ruleFiles(t, tmp, map[string]string{tt.file: tt.text})
			s, err := Load(o)
			if err != nil {
				t.Fatal(err)
			}
			c, err := s.CommandRules()
			if tt.name == "the project's" && trust == "untrusted" {
				if err != nil {
					t.Errorf("%s: nobody reads it: %v", tt.name, err)
				}
				continue
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || c.Policy != nil {
				t.Errorf("%s: %v\nwant %s", tt.name, err, tt.want)
			}
		}
	}
	// A link that leads nowhere: what was there, nobody knows.
	o, tmp := places(t, "", "")
	if err := os.Symlink(filepath.Join(tmp, "gone"), filepath.Join(o.Home, "rules", "z.rules")); err != nil {
		t.Fatal(err)
	}
	s, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CommandRules(); err == nil {
		t.Error("the link leads nowhere, and that is no error")
	}
}

// TestCommandRulesNoFolder: where a folder is to be there is a file. Nobody minds, as long as
// the project is not trusted.
func TestCommandRulesNoFolder(t *testing.T) {
	for trust, fails := range map[string]bool{"trusted": true, "untrusted": false, "": false} {
		o, tmp := places(t, trust, "")
		dir := filepath.Join(tmp, "shop", ".kcodex", "rules")
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := Load(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.CommandRules(); (err != nil) != fails {
			t.Errorf("trust %q: %v", trust, err)
		}
	}
}

// TestCommandRulesAddUp: each layer of requirements adds its rules to the others'.
func TestCommandRulesAddUp(t *testing.T) {
	rule := func(name string) map[string]any {
		return map[string]any{"rules": map[string]any{"prefix_rules": []any{map[string]any{"pattern": []any{map[string]any{"token": name}}, "decision": "forbidden"}}}}
	}
	s := &Stack{Requirements: Requirements{Layers: []Layer{{Kind: System, Path: "/etc/kcodex/requirements.toml", Values: rule("a")}, {Kind: Cloud, Path: "office (1)", Values: rule("b")}}}}
	c, err := s.CommandRules()
	if err != nil || len(c.Policy.Rules) != 2 || len(c.Policy.Stops("a; b")) != 2 {
		t.Errorf("%v %+v", err, c)
	}
}

// TestCommandRulesSaved: what the user said yes to from now on is for its project alone, is not
// with the rules, and is where kcodex will look again. Lesson 116.
func TestCommandRulesSaved(t *testing.T) {
	for _, tt := range []struct {
		name, trust string
		saved, from bool
	}{{"trusted", "trusted", true, true}, {"nothing said", "", true, true}, {"not trusted", "untrusted", false, false}} {
		t.Run(tt.name, func(t *testing.T) {
			o, tmp := places(t, tt.trust, "")
			load := func(cwd string) CommandRules {
				t.Helper()
				o.Cwd = filepath.Join(tmp, cwd)
				s, err := Load(o)
				if err != nil {
					t.Fatal(err)
				}
				c, err := s.CommandRules()
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			c := load("shop/web")
			if (c.Saved != nil) != tt.saved {
				t.Fatalf("there is a place to keep it: %v", c.Saved != nil)
			}
			if !tt.saved {
				return
			}
			before := len(c.Policy.Rules)
			path, err := c.Saved.Keep([][]string{{"make", "test"}}, remember.From{})
			if err != nil || filepath.Dir(path) != filepath.Join(o.Home, "rules/saved") {
				t.Fatalf("%s, %v", path, err)
			}
			where := map[string]bool{"shop": true, "shop/web": true, "shop/other": true, "home": false}
			if err := os.Symlink(filepath.Join(tmp, "shop"), filepath.Join(tmp, "link")); err == nil { // some systems let nobody make one
				where["link"], where["link/web"] = true, true
			}
			for cwd, there := range where {
				c := load(cwd)
				if got := c.Saved.Rules().Allow([]string{"make", "test"}) != nil; got != there {
					t.Errorf("in %s it is there: %v", cwd, got)
				}
				if got := slices.ContainsFunc(c.From, func(f RulesFile) bool { return f.Saved && f.Path == path && f.Rules == 1 }); got != there {
					t.Errorf("in %s it is said to be there: %v", cwd, got)
				}
			}
			if c = load("shop/web"); len(c.Policy.Rules) != before {
				t.Error("it is with the rules the user wrote, and would count for as much")
			}
			if err := os.WriteFile(path, []byte("prefix_rule(["), 0o644); err != nil {
				t.Fatal(err)
			}
			s, err := Load(o)
			if err == nil {
				_, err = s.CommandRules()
			}
			if err == nil || !strings.HasPrefix(err.Error(), path+":1") {
				t.Errorf("with a mistake in it: %v", err)
			}
		})
	}
}
