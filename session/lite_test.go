package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// TestLiteFollowsTheModel: each turn asks for Responses Lite if its
// model's catalog entry says so. gpt-6-luna does, gpt-5.5 does not, so
// the second turn's request is plain and the third is Lite again. The
// tools reach the Model the same way each time: moving them is the
// Model's job. Without Lookup, nothing changes. Lesson 25.
func TestLiteFollowsTheModel(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	s := Start(t.Context(), catalogConfig(m))
	next(t, s) // SessionConfigured
	startTurn(t, s, "第一轮")
	for _, name := range []string{"gpt-5.5", "gpt-6-luna"} {
		if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value(name)}); err != nil {
			t.Fatal(err)
		}
		startTurn(t, s, "下一轮")
	}
	var got []bool
	for _, p := range m.Prompts() {
		got = append(got, p.ResponsesLite)
		if len(p.Tools) != 1 || p.Tools[0].Name != "lookup" {
			t.Errorf("%s: tools %v", p.Model, p.Tools)
		}
	}
	if want := []bool{true, false, true}; !slices.Equal(got, want) {
		t.Errorf("ResponsesLite %v, want %v", got, want)
	}

	plain := modeltest.New(t, modeltest.Answer("一。"))
	s = Start(t.Context(), config(plain)) // no Lookup: no catalog to ask
	next(t, s)
	startTurn(t, s, "第一轮")
	if p := plain.Prompts()[0]; p.ResponsesLite {
		t.Error("Responses Lite without a catalog")
	}
}

// TestLiteOverHTTP runs the same switch over HTTP, against the fake API,
// which holds a Lite request to Lite's terms as the API does: a call and
// its result on gpt-6-luna, then a turn on gpt-5.5. The snapshot shows
// both windows' settings, Lite's with context all_turns; the fake reads
// the tools back out of the additional_tools item, so the input shows no
// trace of it. Lesson 25.
func TestLiteOverHTTP(t *testing.T) {
	api := apitest.New(t,
		modeltest.Calls(modeltest.Call("c1", "lookup", `{"q":"go"}`)),
		modeltest.Answer("找到了。"),
		modeltest.Answer("换了模型。"))
	cfg := config(model.Streaming{Client: &codexapi.Client{BaseURL: api.URL(), APIKey: "test"}})
	c := models.BundledCatalog()
	cfg.Lookup = func(name string) models.Info { return c.Lookup(name, models.Bundled) }
	s := Start(t.Context(), cfg)
	next(t, s)
	startTurn(t, s, "查一下 go")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-5.5")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "再说一句")
	modeltest.MatchSnapshot(t, "lite_switch", api.Prompts())
}
