package session

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// searching is config with web search on.
func searching(m model.Model) Config {
	cfg := config(m)
	cfg.WebSearch = websearch.Config{Mode: websearch.Cached}
	return cfg
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestWebSearchTurn: the model may search in every request, web_search the
// last of its tools. A reply that searches, then answers, is one request:
// there is no call to run. One that searches, then calls a tool of ours,
// is followed by one more, with the search in its place, as it came; so is
// the next turn's.
func TestWebSearchTurn(t *testing.T) {
	search, page := modeltest.Search("sqlite latest version", "sqlite releaselog"), modeltest.OpenPage("https://sqlite.org/changes.html")
	m := modeltest.New(t, modeltest.Items(search, modeltest.Message("final_answer", "3.55.0。")),
		modeltest.Items(page, modeltest.Call("call_1", "lookup", `{}`)), modeltest.Answer("旧两版。"))
	s := Start(t.Context(), searching(m))
	next(t, s)
	if done := turn(t, s, "SQLite 最新是哪一版？"); done.Err != nil || done.Result.Requests != 1 {
		t.Fatalf("the first turn: %+v, want one request", done)
	}
	if done := turn(t, s, "本机的旧几版？"); done.Err != nil || done.Result.Requests != 2 {
		t.Fatalf("the second turn: %+v, want two requests", done)
	}
	ps := m.Prompts()
	for i, p := range ps {
		if n := len(p.Tools); n != 2 || p.Tools[0].Name != "lookup" || !p.Tools[1].Hosted() {
			t.Errorf("request %d has the tools %+v, want lookup, then web_search", i+1, p.Tools)
		}
	}
	last := ps[2].Input
	if got, want := kinds(last), "developer user web_search_call assistant user web_search_call function_call function_call_output"; got != want {
		t.Fatalf("the last request:\n%s\nwant\n%s", got, want)
	}
	if got, want := asJSON(t, []codexapi.Item{last[2], last[5]}), asJSON(t, []codexapi.Item{search, page}); got != want {
		t.Errorf("the searches went back as\n%s\nwant them as they came\n%s", got, want)
	}
}

// TestWebSearchLeftOut: a session that searched goes on without web
// search. Its requests have no web_search_call, for the server would end
// each with an error: a call and its result say that there was a search, and
// what was looked for (Lesson 108; before, nothing did). The file keeps the
// searches, and with web search on again they are sent again, the same bytes.
func TestWebSearchLeftOut(t *testing.T) {
	search := modeltest.Search("sqlite latest version")
	m := modeltest.New(t, modeltest.Items(modeltest.Reasoning("gpt-6-luna"), search, modeltest.Message("final_answer", "3.55.0。")),
		modeltest.Answer("二。"), modeltest.Answer("三。"))
	cfg := searching(m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	next(t, s)
	path := cfg.Rollout.Path()
	end := func(s *Session, text string) {
		t.Helper()
		if done := turn(t, s, text); done.Err != nil {
			t.Fatal(done.Err)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	end(s, "第一问")
	s, _ = resume(t, path, config(m)) // web search off
	end(s, "第二问")
	s, _ = resume(t, path, searching(m))
	end(s, "第三问")

	ps := m.Prompts()
	if got, want := kinds(ps[1].Input), "developer user reasoning function_call function_call_output assistant user"; got != want || len(ps[1].Tools) != 1 {
		t.Errorf("without web search: %s, tools %+v; want %s, one tool", got, ps[1].Tools, want)
	}
	if got, want := kinds(ps[2].Input), "developer user reasoning web_search_call assistant user assistant user"; got != want {
		t.Fatalf("with it again: %s, want %s", got, want)
	}
	if got, want := asJSON(t, ps[2].Input[3]), asJSON(t, search); got != want {
		t.Errorf("read back from the file, the search is\n%s\nwant\n%s", got, want)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), `"web_search_call"`); n != 1 {
		t.Errorf("the file has the search %d times", n)
	}
}

// TestWebSearchWarmup: a warmup is the turn's first request but for the
// user's words, with web search or without: a search in the history goes
// with the tool, and not without.
func TestWebSearchWarmup(t *testing.T) {
	first := modeltest.New(t, modeltest.Items(modeltest.Search("q"), modeltest.Message("final_answer", "一。")))
	cfg := searching(first)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "第一问")
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []websearch.Mode{websearch.Live, websearch.Disabled} {
		m := &warming{Model: modeltest.New(t, modeltest.Answer("二。"))}
		cfg := config(m)
		cfg.WebSearch.Mode = mode
		s, _ := resume(t, path, cfg)
		submit(t, s, Prewarm{})
		if done := turn(t, s, "第二问"); done.Err != nil {
			t.Fatal(done.Err)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		w, p := m.warmed()[0], m.Prompts()[0]
		if got, want := kinds(w.Input)+" user", kinds(p.Input); got != want {
			t.Errorf("%s: the warmup has %s, the turn %s", mode, got, want)
		}
		if got, want := asJSON(t, w.Tools), asJSON(t, p.Tools); got != want {
			t.Errorf("%s: the warmup has the tools %s, the turn %s", mode, got, want)
		}
		if got := strings.Contains(kinds(w.Input), "web_search_call"); got != (mode == websearch.Live) {
			t.Errorf("%s: the warmup has %s", mode, kinds(w.Input))
		}
	}
}

// TestWebSearchCutShort: the stream breaks after a search is done. The
// request goes out again with the item: it says what was looked for, not
// what was found, which was that reply's alone. The model searches again,
// and that is another search to pay for.
func TestWebSearchCutShort(t *testing.T) {
	search := modeltest.Search("q")
	broken := modeltest.Items(search)
	broken.Events, broken.End = broken.Events[:2], io.ErrUnexpectedEOF
	m := modeltest.New(t, broken, modeltest.Items(modeltest.Search("q"), modeltest.Message("final_answer", "好。")))
	cfg := searching(m)
	cfg.Engine.Process = engine.Streaming // each item goes into the history as it comes: the facade's
	cfg.Engine.Retry = engine.Retry{Max: 1}
	s := Start(t.Context(), cfg)
	next(t, s)
	if done := turn(t, s, "查一下"); done.Err != nil {
		t.Fatal(done.Err)
	}
	if got, want := kinds(m.Prompts()[1].Input), "developer user web_search_call"; got != want {
		t.Errorf("sent again: %s, want %s", got, want)
	}
	if got, want := kinds(s.history.ForPrompt()), "developer user web_search_call web_search_call assistant"; got != want {
		t.Errorf("the history: %s, want %s", got, want)
	}
}
