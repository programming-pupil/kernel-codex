package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 37: which access program a turn asks for.

const (
	blue = codexapi.ProgramDaybreakBlue
	red  = codexapi.ProgramDaybreakRed
	std  = codexapi.ProgramStandard
)

// offering is an entry of model slug that offers programs; nil: the
// catalog says nothing of programs.
func offering(slug string, programs ...string) models.Info {
	m := models.Info{Slug: slug}
	if programs != nil {
		m.AvailableAccessPrograms = &models.AccessPrograms{Cyber: programs}
	}
	return m
}

// TestAccessProgramFor: each way a turn's program is worked out, as
// Codex works it out: exec's program_for_turn for the saved choice, then
// for_provider, for_auth and the host's requirement, request by request.
func TestAccessProgramFor(t *testing.T) {
	auto := func(daybreak bool, p APIKeyPrograms) AccessPrograms {
		return AccessPrograms{Auto: true, Daybreak: daybreak, Provider: p}
	}
	general := offering("gpt-6-luna", std, red, blue)
	const (
		disabled    = "Cyber access programs are disabled for this API-key session."
		noProvider  = "Daybreak requires a model provider with Cyber access program support"
		unavailable = "Daybreak is unavailable for model gpt-6-plain; turn it off or choose a compatible model"
		required    = "this thread requires an allowed explicit access program"
	)
	for _, tc := range []struct {
		name    string
		a       AccessPrograms
		m       models.Info
		want    string
		wantErr string
	}{
		{"nothing asked", AccessPrograms{}, general, "", ""},
		{"by name", AccessPrograms{Program: blue, Provider: ProgramsEnabled}, general, blue, ""},
		{"by name, provider takes none", AccessPrograms{Program: blue}, general, "", ""},
		{"by name, key may not", AccessPrograms{Program: std, Provider: ProgramsDisabled}, general, "", disabled},
		{"by name, before Daybreak", AccessPrograms{Program: std, Auto: true, Daybreak: true, Provider: ProgramsEnabled}, general, std, ""},
		{"by name, not in the catalog", AccessPrograms{Program: red, Provider: ProgramsEnabled}, offering("gpt-6-plain", std), red, ""},

		{"Daybreak on: Blue first", auto(true, ProgramsEnabled), general, blue, ""},
		{"Daybreak on: Red only", auto(true, ProgramsEnabled), offering("gpt-6-cyber", red), red, ""},
		{"Daybreak on: none the model takes", auto(true, ProgramsEnabled), offering("gpt-6-plain", std), "", unavailable},
		{"Daybreak on: the catalog says nothing", auto(true, ProgramsEnabled), offering("gpt-6-luna"), "", ""},
		{"Daybreak on: the catalog says none", auto(true, ProgramsEnabled), offering("gpt-6-luna", []string{}...), "", ""},
		{"Daybreak on: provider takes none", auto(true, ProgramsUnsupported), general, "", noProvider},
		{"Daybreak on: key may not", auto(true, ProgramsDisabled), general, "", disabled},
		{"Daybreak on, cli_daybreak off", AccessPrograms{Daybreak: true, Provider: ProgramsEnabled}, general, "", ""},

		{"Daybreak off: standard", auto(false, ProgramsEnabled), general, std, ""},
		{"Daybreak off: key may not, so none", auto(false, ProgramsDisabled), general, "", ""},
		{"Daybreak off: model has no standard", auto(false, ProgramsEnabled), offering("gpt-6-cyber", red), "", ""},
		{"Daybreak off: provider takes none", auto(false, ProgramsUnsupported), general, "", ""},

		{"required, asked", AccessPrograms{Program: blue, Provider: ProgramsEnabled, Required: []string{blue, red}}, general, blue, ""},
		{"required, none asked", AccessPrograms{Provider: ProgramsEnabled, Required: []string{blue}}, general, "", required},
		{"required, another asked", AccessPrograms{Program: std, Provider: ProgramsEnabled, Required: []string{blue}}, general, "", required},
		{"required, dropped", AccessPrograms{Program: blue, Required: []string{blue}}, general, "", required},
	} {
		got, err := tc.a.For(tc.m)
		if got != tc.want || (err == nil) != (tc.wantErr == "") || err != nil && err.Error() != tc.wantErr {
			t.Errorf("%s: %q, %v; want %q, %q", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

// accessConfig is a session on the bundled catalog, where gpt-6-luna
// offers Standard and Blue and gpt-6.1-sol only Standard, with
// Daybreak on.
func accessConfig(m *modeltest.Model) Config {
	cfg := catalogConfig(m)
	lookup := cfg.Lookup
	cfg.Lookup = func(name string) models.Info {
		e := lookup(name)
		switch name {
		case "gpt-6-luna":
			e.AvailableAccessPrograms = &models.AccessPrograms{Cyber: []string{std, blue}}
		case "gpt-6.1-sol":
			e.AvailableAccessPrograms = &models.AccessPrograms{Cyber: []string{std}}
		}
		return e
	}
	cfg.Access = AccessPrograms{Auto: true, Daybreak: true, Provider: ProgramsEnabled}
	return cfg
}

// TestAccessProgramEachTurn: each turn works its program out from its own
// model. On a model that takes no Daybreak program, the turn sends
// nothing and keeps nothing of its input; back on one that does, the
// next turn asks as before, its request without the refused input.
func TestAccessProgramEachTurn(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("三。"))
	s := Start(t.Context(), accessConfig(m))
	next(t, s) // SessionConfigured
	if done := turn(t, s, "第一轮"); done.Err != nil {
		t.Fatal(done.Err)
	}
	switchTo(t, s, "gpt-6.1-sol")
	done := turn(t, s, "第二轮")
	if done.Err == nil || done.Err.Error() != "Daybreak is unavailable for model gpt-6.1-sol; turn it off or choose a compatible model" ||
		done.Result.Requests != 0 {
		t.Fatalf("turn on gpt-6.1-sol: %d requests, %v", done.Result.Requests, done.Err)
	}
	switchTo(t, s, "gpt-6-luna")
	if done := turn(t, s, "第三轮"); done.Err != nil {
		t.Fatal(done.Err)
	}
	ps := m.Prompts()
	if len(ps) != 2 || ps[0].AccessProgram != blue || ps[1].AccessProgram != blue {
		t.Fatalf("%d requests: %+v", len(ps), ps)
	}
	if got := texts(ps[1].Input); slices.Contains(got, "第二轮") || !slices.Contains(got, "第三轮") {
		t.Errorf("the last request's messages %q: want the refused turn's input left out", got)
	}
}

// TestAccessProgramWarmup: a warmup asks for no program, as Codex's; the
// turn that takes it over asks for its own. What the host requires
// leaves out the warmup, which would ask for none.
func TestAccessProgramWarmup(t *testing.T) {
	m := &warming{Model: modeltest.New(t, modeltest.Answer("好。"))}
	cfg := accessConfig(m.Model)
	cfg.Engine.Model = m
	s := Start(t.Context(), cfg)
	next(t, s)
	submit(t, s, Prewarm{})
	if done := turn(t, s, "你好"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if w := m.warmed(); len(w) != 1 || w[0].AccessProgram != "" {
		t.Fatalf("warmups %+v", w)
	}
	if p := m.Prompts(); len(p) != 1 || p[0].AccessProgram != blue {
		t.Fatalf("requests %+v", p)
	}

	m = &warming{Model: modeltest.New(t, modeltest.Answer("好。"))}
	cfg = accessConfig(m.Model)
	cfg.Engine.Model = m
	cfg.Access.Required = []string{blue, red}
	s = Start(t.Context(), cfg)
	next(t, s)
	submit(t, s, Prewarm{})
	if done := turn(t, s, "你好"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if w := m.warmed(); len(w) != 0 {
		t.Fatalf("a warmup went: %+v", w)
	}
	if p := m.Prompts(); len(p) != 1 || p[0].AccessProgram != blue {
		t.Fatalf("requests %+v", p)
	}
}
