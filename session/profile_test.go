package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 119: a session goes by other permissions from a turn on.

// byName are permissions to choose from: wide lets write where it works, shop nobody look in keys, still
// nobody write; office is what an admin has hold in the place of gone.
func byName(t *testing.T) func(string) (*door.Permissions, error) {
	named := func(name string, lines map[string]any) *door.Permissions {
		p := shop(t, lines)
		p.Profile.Name = name
		return p
	}
	all := map[string]*door.Permissions{
		"wide":  {Profile: access.Default()}, // as what holds where nobody has said anything
		"shop":  named("shop", map[string]any{".": "write", "keys": "deny"}),
		"still": named("still", map[string]any{".": "read"}),
		"gone":  named("office", map[string]any{".": "read"}),
		"wrong": {Profile: access.Profile{Name: "wrong", Files: []access.Line{{At: "x", Mode: access.Deny}}}},
	}
	all["wide"].Profile.Name, all["gone"].Name = "wide", "gone"
	return func(name string) (*door.Permissions, error) {
		if p := all[name]; p != nil {
			return p, nil
		}
		return nil, fmt.Errorf("there is no permission profile %q", name)
	}
}

// toldOf are the messages about permissions, and those with rules, in p.
func toldOf(p model.Prompt) (perms, rules []string) {
	return slices.Collect(fragment.Told(p.Input, fragment.Permissions)), slices.Collect(fragment.Said(p.Input, fragment.AgentsMD))
}

// TestPermissionsChange: the next turn goes by the others, and no call of this one. The model hears of it, behind
// what it was told before, and no more of the rules it is not to read; what it has read, it has.
func TestPermissionsChange(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"keys", ".git"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "keys", "k.txt"), []byte("fake\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("keys/k.txt", filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Skip("no symlinks here:", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	read := func(id string) modeltest.Reply {
		return modeltest.Calls(modeltest.Call(id, "read_file", `{"path":"keys/k.txt"}`))
	}
	gate := modeltest.NewGate()
	m := modeltest.New(t, read("c1"), read("c2").Hold(0, gate), modeltest.Answer("好了。"), read("c3"), modeltest.Answer("好了。"), read("c4"), modeltest.Answer("好了。"))
	find := byName(t)
	s, _ := shelled(t, m, func(c *Config) {
		reg := tools.MustRegistry(tools.ReadFile(root))
		c.Engine.Tools, c.Engine.RunOutput, c.Engine.Parallel, c.Engine.Approval = reg.Specs(), reg.RunOutput, reg.Parallel, reg.Approval
		c.Cwd, c.AgentsMD, c.TellPermissions = dir, &agentsmd.Config{}, true
		c.Permissions, _ = find("wide")
		c.PermissionsFor = find
	})
	change := func(name string) error {
		_, err := s.UpdateSettings(t.Context(), SettingsUpdate{Permissions: Value(name)})
		return err
	}
	begin(t, s, "看看 keys")
	gate.Wait(t)
	if err := change("shop"); err != nil {
		t.Fatal(err)
	}
	if got := s.Settings().Permissions; got != "shop" {
		t.Errorf("it is to go by %s", got)
	}
	gate.Open()
	settled(t, s)
	got := outputs(m)
	if got["c1"] != "fake\n" || got["c2"] != "fake\n" {
		t.Errorf("the turn that ran: %q", got)
	}
	begin(t, s, "再看看")
	settled(t, s)
	reqs := m.Prompts()
	if got := outputs(m); !strings.Contains(got["c3"], `the permissions have ":workspace_roots/keys = deny"`) || got["c1"] != "fake\n" {
		t.Errorf("the next turn: %q", got)
	}
	perms, rules := toldOf(reqs[3])
	if len(perms) != 2 || strings.Contains(perms[0], "files you may read") || !strings.Contains(perms[1], nowOfFiles) || !strings.Contains(perms[1], "\"keys\": shut\n") {
		t.Errorf("told of permissions: %q", perms)
	}
	if len(rules) != 2 || !strings.Contains(rules[0], "fake") || strings.Contains(rules[1], "fake") {
		t.Errorf("told of AGENTS.md: %q", rules)
	}
	for _, tt := range []struct{ name, says string }{
		{"none", `there is no permission profile "none"`}, {"", "permissions is empty"}, {"wrong", "permissions wrong: "},
	} {
		if err := change(tt.name); !errors.Is(err, ErrSettings) || !strings.Contains(err.Error(), tt.says) {
			t.Errorf("%q: %v", tt.name, err)
		}
	}
	if err := change("wide"); err != nil {
		t.Fatal(err)
	}
	begin(t, s, "现在呢")
	settled(t, s)
	if got := outputs(m); got["c4"] != "fake\n" {
		t.Errorf("back where it was: %q", got)
	}
	reqs = m.Prompts()
	perms, rules = toldOf(reqs[len(reqs)-1])
	if len(perms) != 3 || !strings.Contains(perms[2], nowOfFiles) || !strings.Contains(perms[2], "  the working directory: read and change\n") || strings.Contains(perms[2], ": shut") {
		t.Errorf("told of permissions: %q", perms)
	}
	if len(rules) != 3 || !strings.Contains(rules[2], "fake") {
		t.Errorf("told of AGENTS.md: %q", rules)
	}
	if !slices.EqualFunc(reqs[3].Input, reqs[len(reqs)-1].Input[:len(reqs[3].Input)], func(a, b codexapi.Item) bool { return fmt.Sprint(a) == fmt.Sprint(b) }) {
		t.Error("what was said before is not what it was, and the server reads it all anew")
	}
}

// TestPermissionsNotes: what there is to know of others is said as the session comes to go by them, and not again.
func TestPermissionsNotes(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"))
	s, _ := shelled(t, m, func(c *Config) {
		find := byName(t)
		c.Permissions, _ = find("wide")
		c.PermissionsFor = func(name string) (*door.Permissions, error) {
			p, err := find(name)
			if p = p.Clone(); err == nil {
				p.Warnings = []string{"the project has nothing for " + name}
			}
			return p, err
		}
	})
	for _, tt := range []struct{ name, says string }{{"wide", ""}, {"shop", "the project has nothing for shop"}, {"shop", ""}} {
		if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Permissions: Value(tt.name)}); err != nil {
			t.Fatal(err)
		}
		begin(t, s, "看看")
		if _, warned, _, _ := settled(t, s); warned != tt.says {
			t.Errorf("%s: it says %q, want %q", tt.name, warned, tt.says)
		}
	}
}

const nowOfFiles = "What was said before of files, of who is asked, and of what runs, does not hold any more."

// TestPermissionsUnknown: with nobody to ask for others, the name is the one it has.
func TestPermissionsUnknown(t *testing.T) {
	s, _ := shelled(t, modeltest.New(t), func(c *Config) { c.Permissions, _ = byName(t)("wide") })
	for name, ok := range map[string]bool{"wide": true, "shop": false} {
		if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Permissions: Value(name)}); (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A session of another's settings, of which one is gone by now: nothing is let, and not what was before.
	c := Config{Permissions: shop(t, map[string]any{".": "write"})}
	st := c.Settings()
	st.Permissions = "gone"
	if p := c.WithSettings(st).Permissions; p.Called() != "gone" || !p.Holds() || len(p.Profile.Files) > 0 {
		t.Errorf("%+v", p)
	}
}

// TestPermissionsAgreed: what the user said yes to for the session, they said as it could do what it could then.
func TestPermissionsAgreed(t *testing.T) {
	calls := func(id string) []modeltest.Reply {
		return []modeltest.Reply{modeltest.Calls(runCall(id, "touch a")), modeltest.Answer("好了。")}
	}
	m := modeltest.New(t, slices.Concat(calls("c1"), calls("c2"), calls("c3"), calls("c4"), calls("c5"))...)
	s, _ := approving(t, m, func(c *Config) {
		c.Permissions, _ = byName(t)("wide")
		c.PermissionsFor = byName(t)
		c.TellPermissions = true
	})
	turn := func(name string, asked bool) {
		t.Helper()
		if name != "" {
			if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Permissions: Value(name)}); err != nil {
				t.Fatal(err)
			}
		}
		begin(t, s, "做吧")
		if asked {
			_, q := askedOf(t, s)
			say(t, s, q.ID, approval.ApprovedForSession, "")
		}
		if log := restOf(t, s); slices.ContainsFunc(log, func(l string) bool { return strings.HasPrefix(l, "asked") }) {
			t.Errorf("under %s: %q", s.Settings().Permissions, log)
		}
	}
	turn("", true)
	turn("", false)
	turn("still", true)
	turn("still", false)
	turn("wide", true) // not what they said the time before, either
	if perms, _ := toldOf(m.Prompts()[4]); !strings.Contains(perms[len(perms)-1], "the working directory: read only\n") || strings.Contains(perms[len(perms)-1], "touch a") {
		t.Errorf("told: %q", perms)
	}
}

// TestPermissionsNamed: a command knows the name of what holds, and the session's file the one that was asked for.
func TestPermissionsNamed(t *testing.T) {
	const cmd = `echo "$KCODEX_PERMISSION_PROFILE"`
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", cmd)), modeltest.Answer("好了。"), modeltest.Calls(execCall(t, "c2", cmd)), modeltest.Answer("好了。"))
	rec := newRollout(t, t.TempDir(), nil)
	s, _ := shelled(t, m, func(c *Config) {
		c.Approvals = ApprovalsOff
		c.Permissions, _ = byName(t)("shop")
		c.PermissionsFor = byName(t)
		c.Rollout = rec
	})
	begin(t, s, "一")
	settled(t, s)
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Permissions: Value("gone")}); err != nil {
		t.Fatal(err)
	}
	begin(t, s, "二")
	settled(t, s)
	got := outputs(m)
	if !strings.Contains(got["c1"], "shop\n") || !strings.Contains(got["c2"], "office\n") {
		t.Errorf("%q", got)
	}
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for i, l := range saved.Lines {
		var p struct {
			Permissions string `json:"permission_profile"`
			Settings    struct {
				Permissions string `json:"permission_profile"`
			} `json:"thread_settings"`
		}
		if err := json.Unmarshal(l.Payload, &p); err != nil {
			t.Fatal(err)
		}
		if name := p.Permissions + p.Settings.Permissions; name != "" {
			names = append(names, name)
			until := *saved
			until.Lines = saved.Lines[:i+1]
			if got := Restore(&until).Permissions(); got != name {
				t.Errorf("up to line %d it went by %q, want %q", i, got, name)
			}
		}
	}
	if want := []string{"shop", "gone", "gone"}; !slices.Equal(names, want) { // a turn, the change, a turn
		t.Errorf("%q, want %q", names, want)
	}
}

// TestConsentUnderOthers: a script of a turn before runs on under what that turn went by, and asks. What the user
// says to it is for that call: by what holds now they said nothing.
func TestConsentUnderOthers(t *testing.T) {
	q := ApprovalRequested{ID: "q1"}
	q.Text = "touch a"
	for _, tt := range []struct {
		now  string
		want int
	}{{"wide", 1}, {"shop", 0}} {
		p := &consents{}
		p.goBy("wide")
		p.shows("1", "wide", q)
		asked, done := make(chan struct{}), make(chan error, 1)
		go func() {
			_, err := p.open.wait(t.Context(), "q1", nil, func() { close(asked) })
			done <- err
		}()
		<-asked
		p.goBy(tt.now)
		s := &Session{approvals: p}
		if turn, err := s.takeApproval(ApprovalAnswer{ID: "q1", Answer: approval.Answer{Decision: approval.ApprovedForSession}}); err != nil || turn != "1" {
			t.Fatal(turn, err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := len(p.sofar()); got != tt.want || len(p.allowed) != tt.want {
			t.Errorf("under %s: %d agreed to, want %d", tt.now, got, tt.want)
		}
	}
}
