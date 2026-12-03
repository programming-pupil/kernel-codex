package session

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/history"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 24: the effort changes through configuration_update items, and
// the requests keep their prefix.

// kinds is the input of a prompt in a few words: an item's type, or its
// role for a message; a configuration_update with its effort.
func kinds(in []codexapi.Item) string {
	var w []string
	for _, it := range in {
		switch it.Type {
		case "message":
			w = append(w, it.Role)
		case "configuration_update":
			w = append(w, "update:"+it.Reasoning.Effort)
		default:
			w = append(w, it.Type)
		}
	}
	return strings.Join(w, " ")
}

// TestEffortUpdateKeepsPrefix: on a model that reads configuration_update
// items, every request sends the effort the first one sent; the first
// turn records an item with it, a change records another after the
// user's input, and a turn with no change records none. So each request's
// input starts with the whole of the one before. Codex's test
// reasoning_effort_override_preserves_prefix_and_only_appends_on_change
// (core/tests/suite/reasoning_effort_override.rs) checks the same.
func TestEffortUpdateKeepsPrefix(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	cfg := catalogConfig(m)
	cfg.Engine.ModelName = "gpt-6.2-sol"
	s := Start(t.Context(), cfg)
	next(t, s)
	startTurn(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("high")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第二轮")
	startTurn(t, s, "第三轮")
	if got, want := sent(m), []string{"gpt-6.2-sol/low//low/", "gpt-6.2-sol/low//low/", "gpt-6.2-sol/low//low/"}; !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q: the effort of the first request, all along", got, want)
	}
	ps := m.Prompts()
	want := []string{
		"developer user update:low",
		"developer user update:low assistant user update:high",
		"developer user update:low assistant user update:high assistant user",
	}
	for i, p := range ps {
		if got := kinds(p.Input); got != want[i] {
			t.Errorf("request %d input: %s\nwant %s", i+1, got, want[i])
		}
		if i > 0 && !hasPrefix(t, p.Input, ps[i-1].Input) {
			t.Errorf("request %d does not start with request %d's input", i+1, i)
		}
	}
}

// hasPrefix reports whether in starts with prefix, byte for byte as sent.
func hasPrefix(t *testing.T, in, prefix []codexapi.Item) bool {
	t.Helper()
	a, err := json.Marshal(in[:min(len(in), len(prefix))])
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(prefix)
	if err != nil {
		t.Fatal(err)
	}
	return string(a) == string(b)
}

// TestEffortUpdateOtherModel: a model that does not read the items gets
// none, and the effort in the request itself; the items stay in the
// history. Back on the first model, it pins its effort afresh: a new
// baseline, a new item.
func TestEffortUpdateOtherModel(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	cfg := catalogConfig(m)
	cfg.Engine.ModelName = "gpt-6.2-sol"
	s := Start(t.Context(), cfg)
	next(t, s)
	startTurn(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-6-luna"), Effort: Value("high")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第二轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Model: Value("gpt-6.2-sol")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第三轮")
	if got, want := sent(m), []string{"gpt-6.2-sol/low//low/", "gpt-6-luna/high//low/", "gpt-6.2-sol/high//low/"}; !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q", got, want)
	}
	want := []string{
		"developer user update:low",
		"developer user assistant user",
		"developer user update:low assistant user assistant user update:high",
	}
	for i, p := range m.Prompts() {
		if got := kinds(p.Input); got != want[i] {
			t.Errorf("request %d input: %s\nwant %s", i+1, got, want[i])
		}
	}
}

// TestEffortUpdateUnknown: an effort the API does not know goes into the
// request as it is, and into no item; a known one after it pins afresh.
func TestEffortUpdateUnknown(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	cfg := catalogConfig(m)
	cfg.Engine.ModelName = "gpt-6.2-sol"
	cfg.Engine.Reasoning = &codexapi.Reasoning{Effort: "turbo"}
	s := Start(t.Context(), cfg)
	next(t, s)
	startTurn(t, s, "第一轮")
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Effort: Value("medium")}); err != nil {
		t.Fatal(err)
	}
	startTurn(t, s, "第二轮")
	if got, want := sent(m), []string{"gpt-6.2-sol/turbo//low/", "gpt-6.2-sol/medium//low/"}; !slices.Equal(got, want) {
		t.Errorf("sent %q,\nwant %q", got, want)
	}
	if got, want := kinds(m.Prompts()[1].Input), "developer user assistant user update:medium"; got != want {
		t.Errorf("request 2 input: %s\nwant %s", got, want)
	}
}

// TestEffortUpdateEvent: the item recorded is reported, as input is,
// after TurnStarted and before the request that carries it.
func TestEffortUpdateEvent(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"))
	cfg := catalogConfig(m)
	cfg.Engine.ModelName = "gpt-6.2-sol"
	s := Start(t.Context(), cfg)
	next(t, s)
	r, err := s.StartTurn(t.Context(), "第一轮")
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for {
		ev := next(t, s)
		switch msg := ev.Msg.(type) {
		case TurnEvent:
			switch e := msg.Event.(type) {
			case engine.InputRecorded:
				seen = append(seen, "recorded "+kinds([]codexapi.Item{e.Item}))
			case engine.RequestSent:
				seen = append(seen, "request "+e.Effort)
			}
		case TurnComplete:
			if ev.ID == r.TurnID {
				if want := []string{"recorded update:low", "request low"}; !slices.Equal(seen, want) {
					t.Errorf("events %q, want %q", seen, want)
				}
				return
			}
		}
	}
}

// TestUpdatesView: a model that reads the items gets the last of several
// in a row; one that does not, none. The history keeps them all.
func TestUpdatesView(t *testing.T) {
	var h history.History
	h.Record(codexapi.UserMessage("一"), codexapi.ConfigurationUpdate("low"), codexapi.ConfigurationUpdate("high"),
		codexapi.UserMessage("二"), codexapi.ConfigurationUpdate("medium"))
	if got, want := kinds(updatesView{History: &h, reads: true}.ForPrompt()), "user update:high user update:medium"; got != want {
		t.Errorf("reads: %s, want %s", got, want)
	}
	if got, want := kinds(updatesView{History: &h}.ForPrompt()), "user user"; got != want {
		t.Errorf("does not read: %s, want %s", got, want)
	}
	if got, want := kinds(h.ForPrompt()), "user update:low update:high user update:medium"; got != want {
		t.Errorf("history: %s, want %s", got, want)
	}
}
