package execpolicy

import (
	"encoding/json"
	"testing"
)

// TestCheck: what Check says is what codex execpolicy check says: the second of each pair is
// what its README and its tests have (codex-rs/execpolicy, v0.172.0).
func TestCheck(t *testing.T) {
	p, err := Read("a.rules", `
prefix_rule(["git", "status"])
prefix_rule(["git"], "prompt", justification = "look first")
prefix_rule(["npm", ["i", "install"]], "forbidden")
prefix_rule(["Make"], canonical_matching = True)
prefix_rule(["gh"])
host_executable(name = "git", paths = ["/usr/bin/git"])
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args    []string
		resolve bool
		want    string
		comes   Decision
	}{
		{[]string{"git", "status", "-s"}, false, `[{"matchedPrefix":["git","status"],"decision":"allow"},{"matchedPrefix":["git"],"decision":"prompt","justification":"look first"}]`, Prompt},
		{[]string{"npm", "install", "x"}, false, `[{"matchedPrefix":["npm","install"],"decision":"forbidden"}]`, Forbidden},
		{[]string{"npm"}, false, `null`, ""},
		{[]string{"make", "x"}, false, `[{"matchedPrefix":["make"],"decision":"allow"}]`, Allow},
		{[]string{"/usr/bin/git", "status"}, false, `null`, ""},
		{[]string{"/usr/bin/git", "status"}, true, `[{"matchedPrefix":["git","status"],"decision":"allow","resolvedProgram":"/usr/bin/git"},{"matchedPrefix":["git"],"decision":"prompt","resolvedProgram":"/usr/bin/git","justification":"look first"}]`, Prompt},
		{[]string{"/tmp/git", "status"}, true, `null`, ""},
		{[]string{"/tmp/gh"}, true, `[{"matchedPrefix":["gh"],"decision":"allow","resolvedProgram":"/tmp/gh"}]`, Allow},
		{[]string{"./gh"}, true, `null`, ""},
		{nil, true, `null`, ""},
	} {
		found, comes := p.Check(tt.args, tt.resolve)
		got, err := json.Marshal(found)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tt.want || comes != tt.comes {
			t.Errorf("%q, %v: %s, %q\nwant %s, %q", tt.args, tt.resolve, got, comes, tt.want, tt.comes)
		}
	}
	if found, comes := (*Policy)(nil).Check([]string{"ls"}, true); found != nil || comes != "" {
		t.Errorf("no rules: %v, %q", found, comes)
	}
}
