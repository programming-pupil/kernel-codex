package session

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
)

// TestSettingsApply: an update changes the fields it sets and leaves the
// others; the effort can be left, cleared or set; a change that is not
// good is refused whole, the settings as they were.
func TestSettingsApply(t *testing.T) {
	dir := t.TempDir()
	start := Settings{Model: "gpt-6-luna", Effort: "high", Approval: ApprovalOnRequest, Cwd: dir}
	cases := []struct {
		name   string
		update SettingsUpdate
		want   Settings
		err    string // in the error, if refused
	}{
		{"nothing", SettingsUpdate{}, start, ""},
		{"model only", SettingsUpdate{Model: Value("gpt-5.5")},
			Settings{Model: "gpt-5.5", Effort: "high", Approval: ApprovalOnRequest, Cwd: dir}, ""},
		{"effort set", SettingsUpdate{Effort: Value("low")},
			Settings{Model: "gpt-6-luna", Effort: "low", Approval: ApprovalOnRequest, Cwd: dir}, ""},
		{"effort cleared", SettingsUpdate{Effort: Value("")},
			Settings{Model: "gpt-6-luna", Effort: "", Approval: ApprovalOnRequest, Cwd: dir}, ""},
		{"approval and cwd", SettingsUpdate{Approval: Value(ApprovalNever), Cwd: Value(filepath.Join(dir, "sub", "..", "b"))},
			Settings{Model: "gpt-6-luna", Effort: "high", Approval: ApprovalNever, Cwd: filepath.Join(dir, "b")}, ""},
		{"cwd cleared", SettingsUpdate{Cwd: Value("")},
			Settings{Model: "gpt-6-luna", Effort: "high", Approval: ApprovalOnRequest}, ""},
		{"relative cwd", SettingsUpdate{Cwd: Value("sub")}, start, `cwd "sub" is not an absolute path`},
		{"empty model", SettingsUpdate{Model: Value("")}, start, "model is empty"},
		{"good model, bad approval", SettingsUpdate{Model: Value("gpt-5.5"), Approval: Value("sometimes")}, start,
			`approval "sometimes" is none of untrusted, on-request, never`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := start.Apply(c.update)
			if c.err == "" && err != nil {
				t.Fatalf("Apply(%v): %v", c.update, err)
			}
			if c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("Apply(%v): error %v, want one that says %q", c.update, err, c.err)
			}
			if got != c.want {
				t.Errorf("Apply(%v) = %+v, want %+v", c.update, got, c.want)
			}
		})
	}
	// Two things wrong: both are said, in one line.
	_, err := start.Apply(SettingsUpdate{Model: Value(""), Cwd: Value("sub")})
	if err == nil || err.Error() != `model is empty; cwd "sub" is not an absolute path` {
		t.Errorf("two wrong: %v", err)
	}
}

// TestUpdateString: what an update sets, in the order of Settings; what
// it leaves is not listed, a cleared effort is.
func TestUpdateString(t *testing.T) {
	u := SettingsUpdate{Cwd: Value("/w"), Effort: Value(""), Model: Value("gpt-5.5")}
	if got, want := u.String(), "model=gpt-5.5 effort= cwd=/w"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if !(SettingsUpdate{}).IsZero() || u.IsZero() {
		t.Error("IsZero")
	}
}

// TestConfigSettings: the settings in a config, and a copy with others in
// it that leaves the config, and the Reasoning it points to, as they
// were.
func TestConfigSettings(t *testing.T) {
	r := &codexapi.Reasoning{Effort: "high", Context: "all_turns"}
	c := Config{Engine: engine.Config{ModelName: "gpt-6-luna", Reasoning: r}}
	st := c.Settings()
	if want := (Settings{Model: "gpt-6-luna", Effort: "high", Approval: ApprovalOnRequest}); st != want {
		t.Fatalf("Settings() = %+v, want %+v", st, want)
	}
	st.Model, st.Effort, st.Cwd = "gpt-5.5", "low", t.TempDir()
	next := c.withSettings(st)
	if got := next.Settings(); got != st {
		t.Errorf("withSettings: %+v, want %+v", got, st)
	}
	if next.Engine.Reasoning == r || next.Engine.Reasoning.Context != "all_turns" {
		t.Errorf("Reasoning: %+v, want a new one, with the context kept", next.Engine.Reasoning)
	}
	if c.Engine.ModelName != "gpt-6-luna" || r.Effort != "high" || c.Cwd != "" {
		t.Errorf("the config changed: %s, %+v, %q", c.Engine.ModelName, r, c.Cwd)
	}
	st.Effort = ""
	if next := c.withSettings(st); next.Engine.Reasoning != nil {
		t.Errorf("no effort: Reasoning %+v, want none", next.Engine.Reasoning)
	}
}
