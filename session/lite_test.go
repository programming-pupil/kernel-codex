package session

import (
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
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
