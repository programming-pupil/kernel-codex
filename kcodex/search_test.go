package kcodex_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 64: Config.Searcher.

// TestWhoSearches: the Agent that asks OpenAI's own API searches there; one
// that asks another address does not suppose it can. Where there is a
// Searcher, a model asked over Responses Lite stays with it.
func TestWhoSearches(t *testing.T) {
	nobody := kcodex.WebSearch{}
	cached := kcodex.WebSearch{Mode: kcodex.WebSearchCached}
	gateway := &codexapi.Client{BaseURL: "https://gw.test/v1"}
	for _, tt := range []struct {
		name, model string
		cfg         kcodex.Config
		want        string // the last tool, "" for none
		lite        bool
		own         int // the tools the Agent runs: web.run, for whichever model
	}{
		{"OpenAI", "gpt-6-luna", kcodex.Config{APIKey: "test", WebSearch: cached}, "web", true, 1},
		{"OpenAI, not over Lite", "gpt-5.5", kcodex.Config{APIKey: "test", WebSearch: cached}, "web_search", false, 1},
		{"OpenAI, off", "gpt-6-luna", kcodex.Config{APIKey: "test", WebSearch: nobody}, "", true, 0},
		{"a gateway", "gpt-6-luna", kcodex.Config{APIKey: "test", BaseURL: "https://gw.test/v1", WebSearch: cached}, "web_search", false, 0},
		{"a gateway that has it", "gpt-6-luna", kcodex.Config{APIKey: "test", BaseURL: "https://gw.test/v1", WebSearch: cached, Searcher: gateway}, "web", true, 1},
		{"a Model of one's own", "gpt-6-luna", kcodex.Config{Model: model.Streaming{Client: gateway}, WebSearch: cached}, "web_search", false, 0},
		{"Chat Completions", "gpt-6-luna", kcodex.Config{Model: model.Chat{Client: gateway}, WebSearch: cached, Searcher: gateway}, "", false, 0},
	} {
		tt.cfg.ModelName = tt.model
		a, err := kcodex.New(tt.cfg)
		if err != nil {
			t.Fatal(err)
		}
		ts, err := a.ToolsFor(tt.model)
		got := ""
		if len(ts) > 0 {
			got = ts[len(ts)-1].Name
		}
		if own := len(a.ToolSpecs()); own != tt.own {
			t.Errorf("%s: the Agent has %d tools of its own, want %d", tt.name, own, tt.own)
		}
		if err != nil || got != tt.want || len(ts) > 1 || a.Model().UseResponsesLite != tt.lite {
			t.Errorf("%s: %d tools, the last %q, Lite %v, %v; want %q, Lite %v", tt.name, len(ts), got, a.Model().UseResponsesLite, err, tt.want, tt.lite)
		}
	}
}

// TestSearchResumedAndForked: what was found is in the history, so a
// session read back has it, and a fork too. The references are the
// server's, kept by the session's id: resumed, the session has the id it
// had, and opens the page by its reference; the fork has one of its own,
// and does not: it opens the page by the address, which it reads in the
// history.
func TestSearchResumedAndForked(t *testing.T) {
	run := func(id, args string) modeltest.Reply {
		it := modeltest.Call(id, "run", args)
		it.Namespace = "web"
		return modeltest.Calls(it)
	}
	const byRef, byAddress = `{"open":[{"ref_id":"turn0search0"}]}`, `{"open":[{"ref_id":"https://sqlite.test/news"}]}`
	api := apitest.New(t, run("call_1", `{"search_query":[{"q":"news"}]}`), modeltest.Answer("3.99.0。"),
		run("call_2", byRef), modeltest.Answer("恢复。"),
		run("call_3", byRef), run("call_4", byAddress), modeltest.Answer("分叉。"))
	web := &apitest.Web{Pages: []apitest.Page{{URL: "https://sqlite.test/news", Title: "News", Text: "3.99.0 is out."}}}
	api.ServeSearch(web.Reply)
	client := &codexapi.Client{BaseURL: api.URL(), APIKey: "test"}
	a, err := kcodex.New(kcodex.Config{Model: model.Streaming{Client: client}, Searcher: client, ModelName: "gpt-6-luna",
		SessionsDir: filepath.Join(t.TempDir(), "sessions"), WebSearch: kcodex.WebSearch{Mode: kcodex.WebSearchLive}})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(s *kcodex.Session, q string) {
		t.Helper()
		if _, err := s.Run(context.Background(), q, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s := a.Start(t.Context())
	ask(s, "最新是哪一版？")
	r, err := a.ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	ask(r, "打开那一页")
	f, err := a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Through: "1"})
	if err != nil {
		t.Fatal(err)
	}
	ask(f, "打开那一页")

	ps, qs := api.Prompts(), api.Searches()
	if len(ps) != 7 || len(qs) != 4 {
		t.Fatalf("%d requests, %d searches", len(ps), len(qs))
	}
	output := func(p model.Prompt, callID string) string {
		for _, it := range p.Input {
			if it.IsToolOutput() && it.CallID == callID {
				return it.Output
			}
		}
		return ""
	}
	found := output(ps[1], "call_1")
	for i, p := range ps[1:] {
		if got := output(p, "call_1"); got == "" || got != found {
			t.Errorf("request %d has, of the first search, %q", i+2, got)
		}
	}
	if qs[1].ID != s.ID() || r.ID() != s.ID() || !strings.Contains(output(ps[3], "call_2"), "L0: 3.99.0 is out.") {
		t.Errorf("resumed as %s, searched as %s:\n%s", r.ID(), qs[1].ID, output(ps[3], "call_2"))
	}
	if qs[2].ID != f.ID() || f.ID() == s.ID() || !strings.Contains(output(ps[5], "call_3"), "invalid ref_id") {
		t.Errorf("forked as %s, searched as %s:\n%s", f.ID(), qs[2].ID, output(ps[5], "call_3"))
	}
	if !strings.Contains(output(ps[6], "call_4"), "L0: 3.99.0 is out.") {
		t.Errorf("by its address:\n%s", output(ps[6], "call_4"))
	}
	for i, q := range qs {
		if q.Header.Get("Authorization") != "Bearer test" || q.Settings.ExternalWebAccess != true || q.Model != "gpt-6-luna" {
			t.Errorf("search %d: %+v", i+1, q)
		}
	}
}
