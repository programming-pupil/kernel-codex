package session

import (
	"errors"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// Lesson 24: each turn works out what its requests send from the catalog
// entry of the model it asks for.

// catalogConfig is config(m) with the built-in catalog to look models up.
func catalogConfig(m *modeltest.Model) Config {
	cfg := config(m)
	c := models.BundledCatalog()
	cfg.Lookup = func(name string) models.Info { return c.Lookup(name, models.Bundled) }
	return cfg
}

// sent is what each prompt m received asks for, in one line each:
// model/effort/summary/verbosity/tier, "" for what it leaves out.
func sent(m *modeltest.Model) []string {
	var got []string
	for _, p := range m.Prompts() {
		var effort, summary, verbosity string
		if r := p.Reasoning; r != nil {
			effort, summary = r.Effort, r.Summary
		}
		if p.Text != nil {
			verbosity = p.Text.Verbosity
		}
		got = append(got, p.Model+"/"+effort+"/"+summary+"/"+verbosity+"/"+p.ServiceTier)
	}
	return got
}

// TestParamsFollowTheModel: with no effort set, a turn asks for its
// model's default effort; after the model changes, the next turn asks for
// the new model's default, not the old one's. An effort set stays, on any
// model. Neither model reads configuration_update items: the effort set
// goes into the request itself.
func TestParamsFollowTheModel(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	s := Start(t.Context(), catalogConfig(m))
	next(t, s) // SessionConfigured
	startTurn(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-5.6-sol")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第二轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("high")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第三轮")
	want := []string{"gpt-6-luna/medium//low/", "gpt-5.6-sol/low//low/", "gpt-5.6-sol/high//low/"}
	if got := sent(m); !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q", got, want)
	}
	if st := s.Settings(); st.Effort != "high" || st.Summary != "" {
		t.Errorf("settings %+v: the defaults are the model's, not written into them", st)
	}
}

// TestParamsSummaryAndTier: a summary and a tier set go out as the model
// takes them: "fast" as priority, and no tier for a model that lists
// none. An alias effort is resolved for each model.
func TestParamsSummaryAndTier(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	cfg := catalogConfig(m)
	cfg.Verbosity = "high"
	s := Start(t.Context(), cfg)
	next(t, s)
	u := SettingsUpdate{Effort: Value("ultra"), Summary: Value("auto"), ServiceTier: Value("fast")}
	if _, err := s.UpdateSettings(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-daybreak-blue-latest")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第二轮")
	want := []string{"gpt-6-luna/max/auto/high/priority", "gpt-daybreak-blue-latest/max/auto/high/"}
	if got := sent(m); !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q", got, want)
	}
}

// TestParamsNoLookup: without Config.Lookup, requests send the settings as
// they are: no default effort, no verbosity.
func TestParamsNoLookup(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"))
	cfg := config(m)
	cfg.Engine.Reasoning = &codexapi.Reasoning{Summary: "auto"}
	cfg.Verbosity = "high"
	s := Start(t.Context(), cfg)
	next(t, s)
	startTurn(t, s, "第一轮")
	if got, want := sent(m), []string{"gpt-6-luna//auto//"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	if mi := s.Model(); mi.Slug != "" {
		t.Errorf("Model() %q, want the zero Info", mi.Slug)
	}
}

// TestSessionModel: Model is the entry of the model in force, and follows
// a change.
func TestSessionModel(t *testing.T) {
	s := Start(t.Context(), catalogConfig(modeltest.New(t)))
	next(t, s)
	if mi := s.Model(); mi.Slug != "gpt-6-luna" || mi.DefaultReasoningLevel != "medium" {
		t.Errorf("Model() %q %q, want gpt-6-luna medium", mi.Slug, mi.DefaultReasoningLevel)
	}
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-6.2-sol")}); err != nil {
		t.Fatal(err)
	}
	if mi := s.Model(); mi.Slug != "gpt-6.2-sol" || mi.DefaultReasoningLevel != "low" {
		t.Errorf("Model() %q %q, want gpt-6.2-sol low", mi.Slug, mi.DefaultReasoningLevel)
	}
}

// TestSettingsSummary: a summary is one of four, or none set; the settings
// keep it as set, and a change can clear it.
func TestSettingsSummary(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s)
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Summary: Value("short")}); !errors.Is(err, ErrSettings) {
		t.Errorf("summary short: %v, want ErrSettings", err)
	}
	st, err := s.UpdateSettings(t.Context(), SettingsUpdate{Summary: Value("detailed"), ServiceTier: Value("flex")})
	if err != nil || st.Summary != "detailed" || st.ServiceTier != "flex" {
		t.Fatalf("UpdateSettings: %+v, %v", st, err)
	}
	if got, want := (SettingsUpdate{Summary: Value(""), ServiceTier: Value("flex")}).String(), "summary= tier=flex"; got != want {
		t.Errorf("String() %q, want %q", got, want)
	}
	if st, _ := s.UpdateSettings(t.Context(), SettingsUpdate{Summary: Value("")}); st.Summary != "" || st.ServiceTier != "flex" {
		t.Errorf("after clearing the summary: %+v", st)
	}
}
