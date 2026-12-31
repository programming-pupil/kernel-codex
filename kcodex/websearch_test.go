package kcodex_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 63: Config.WebSearch.

// toolNames are the names of the tools a request has.
func toolNames(p model.Prompt) string {
	var names []string
	for _, t := range p.Tools {
		names = append(names, t.Name)
	}
	return strings.Join(names, " ")
}

// TestWebSearchLeavesLite: gpt-6.2-sol is asked through Responses Lite,
// where the server refuses its own tools. With web search on, it is asked
// the plain way, and may search; the Agent says both. The search is an
// event, and the reply that has it answers too: one request.
func TestWebSearchLeavesLite(t *testing.T) {
	for _, mode := range []kcodex.WebSearchMode{"", kcodex.WebSearchDisabled, kcodex.WebSearchLive} {
		for _, l := range kcodextest.Layers {
			t.Run(string(mode)+" "+l.String(), func(t *testing.T) {
				on := mode == kcodex.WebSearchLive
				reply, want, seen := modeltest.Answer("不知道。"), "read_file list_dir", ""
				if on {
					reply = modeltest.Items(modeltest.Search("go release"), modeltest.Message("final_answer", "1.27.5。"))
					want, seen = want+" web_search", "web_search_call"
				}
				h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{ModelName: "gpt-6.2-sol",
					WebSearch: kcodex.WebSearch{Mode: mode}}}, reply)
				res, err := h.Run("Go 最新是哪一版？")
				if err != nil || res.Requests != 1 {
					t.Fatalf("%+v, %v; want one request", res, err)
				}
				p := h.Prompts()[0]
				if got := toolNames(p); got != want || p.ResponsesLite == on {
					t.Errorf("tools %q, Lite %v; want %q, Lite %v", got, p.ResponsesLite, want, !on)
				}
				if h.Session.Model().UseResponsesLite == on {
					t.Errorf("the session says its model is asked through Lite: %v", !on)
				}
				if got := strings.Contains(h.Timeline(), "web_search_call go release"); got != (seen != "") {
					t.Errorf("the events:\n%s", h.Timeline())
				}
			})
		}
	}
}

// TestWebSearchToolsFor: ToolsFor is what a model is sent, web_search with
// it; ToolSpecs are the program's own tools. What the caller does to its
// Config after New changes neither. A Config that cannot work is refused.
func TestWebSearchToolsFor(t *testing.T) {
	cfg := kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-6-luna", Tools: []kcodex.Tool{kcodex.UpdatePlan()},
		WebSearch: kcodex.WebSearch{Mode: kcodex.WebSearchCached, AllowedDomains: []string{"go.dev"}}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.WebSearch.AllowedDomains[0] = "example.com"
	got, err := a.ToolsFor("gpt-6-luna")
	if err != nil || len(got) != 2 || got[1].WebSearch == nil || !slices.Equal(got[1].WebSearch.Filters.AllowedDomains, []string{"go.dev"}) {
		t.Errorf("ToolsFor: %+v, %v", got, err)
	}
	if own := a.ToolSpecs(); len(own) != 1 || own[0].Name != "update_plan" {
		t.Errorf("ToolSpecs: %+v", own)
	}
	cfg.WebSearch.AllowedDomains[0] = "https://go.dev"
	if _, err := kcodex.New(cfg); err == nil || !strings.Contains(err.Error(), `Config.WebSearch: allowed domain "https://go.dev"`) {
		t.Errorf("a domain that is an address: %v", err)
	}
}

// TestWebSearchForkAndRollback: a search belongs to the turn it was made
// in. A fork takes it along, or not, with that turn, and a rollback drops
// it with that turn: what is sent starts as the source's request did.
func TestWebSearchForkAndRollback(t *testing.T) {
	searched := func(q, answer string) modeltest.Reply {
		return modeltest.Items(modeltest.Search(q), modeltest.Message("final_answer", answer))
	}
	m := modeltest.New(t, searched("a", "一。"), searched("b", "二。"), modeltest.Answer("三。"),
		modeltest.Answer("分叉。"), modeltest.Answer("回滚。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: filepath.Join(t.TempDir(), "sessions"),
		WebSearch: kcodex.WebSearch{Mode: kcodex.WebSearchLive}})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	for _, q := range []string{"第一轮", "第二轮", "第三轮"} {
		run(t, s, q)
	}
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Through: "2"})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	run(t, f, "分叉问一句")
	r, err := a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	run(t, r, "改问第二轮")

	ps := m.Prompts()
	third := ps[2].Input // user, search, answer, user, search, answer, user
	if len(third) != 7 || third[1].Type != "web_search_call" || third[4].Type != "web_search_call" {
		t.Fatalf("the third turn's request: %q", said(ps[2]))
	}
	if got := ps[3].Input; len(got) != 7 || !prefix(t, got, third[:6]) {
		t.Errorf("the fork's request: %q", said(ps[3]))
	}
	if got := ps[4].Input; len(got) != 4 || !prefix(t, got, third[:3]) {
		t.Errorf("the request after the rollback: %q", said(ps[4]))
	}
}

// TestWebSearchOnAnotherServer: a session that searched on OpenAI's API is
// resumed where there is no such tool. Over Chat Completions, the Agent
// does not offer it, whatever Config says; on another server, the program
// turns it off. Either way no web_search_call is sent, only that there was a
// search (Lesson 108), and the turn goes through.
func TestWebSearchOnAnotherServer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	on := kcodex.WebSearch{Mode: kcodex.WebSearchLive}
	first := agentAt(t, dir, modeltest.New(t, modeltest.Items(modeltest.Search("q"), modeltest.Message("final_answer", "一。"))), on)
	s := first.Start(t.Context())
	run(t, s, "第一轮")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, chat := range []bool{false, true} {
		api := apitest.New(t, modeltest.Answer("二。"))
		client := &codexapi.Client{BaseURL: api.URL(), APIKey: "test"}
		var m kcodex.Model = model.Streaming{Client: client}
		search := kcodex.WebSearch{}
		if chat {
			api.Chat()
			m, search = model.Chat{Client: client}, on
		}
		r, err := agentAt(t, dir, m, search).ResumeID(t.Context(), s.ID())
		if err != nil {
			t.Fatal(err)
		}
		run(t, r, "第二轮")
		p := api.Prompts()[0]
		if got := said(p); slices.Contains(got, "web_search_call") || !slices.Contains(got, "assistant 一。") || toolNames(p) != "" {
			t.Errorf("Chat %v: the request says %q, tools %q", chat, got, toolNames(p))
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func agentAt(t *testing.T, dir string, m kcodex.Model, search kcodex.WebSearch) *kcodex.Agent {
	t.Helper()
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "gpt-6-luna", SessionsDir: dir, WebSearch: search, MaxRetries: -1})
	if err != nil {
		t.Fatal(err)
	}
	return a
}
