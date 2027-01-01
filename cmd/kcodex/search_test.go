package main

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/websearch"
)

func webCall(id, args string) codexapi.Item {
	it := modeltest.Call(id, "run", args)
	it.Namespace = "web"
	return it
}

// TestExecWebRun: exec at a provider that has the standalone search. The
// model stays with Responses Lite and has web.run; its searches go to the
// provider, with its key, headers and query; the user sees what was asked
// for and which pages came, not what is in them. Resumed, the session has
// the pages still. Lesson 64.
func TestExecWebRun(t *testing.T) {
	s := apitest.New(t, modeltest.Calls(webCall("call_1", `{"search_query":[{"q":"sqlite news"},{"q":"wal"}]}`)), modeltest.Answer("3.99.0。"),
		modeltest.Calls(webCall("call_2", `{"open":[{"ref_id":"https://go.dev/doc/"}]}`)), modeltest.Answer("打不开。"))
	web := &apitest.Web{Pages: []apitest.Page{{URL: "https://sqlite.test/news", Title: "SQLite News", Text: "3.99.0 is out.\x1b]0;mine\a"},
		{URL: "https://sqlite.test/wal", Title: "Write-Ahead \x1b[31mLogging", Text: "wal"}}}
	s.ServeSearch(web.Reply)
	configHome(t, "model = \"gpt-6-luna\"\nmodel_provider = \"gw\"\nweb_search = \"live\"\n[tools.web_search]\nallowed_domains = [\"sqlite.test\"]\n"+
		"[model_providers.gw]\nname = \"Gateway\"\nbase_url = \""+s.URL()+"\"\nenv_key = \"GW_KEY\"\nsupports_standalone_web_search = true\n"+
		"query_params = { v = \"1\" }\nhttp_headers = { X-Team = \"lab\" }\n", "")
	t.Setenv("GW_KEY", "test-key")
	workDir(t)

	answer, on := execOut(t, "exec", "SQLite 最新是哪一版？")
	_, after := execOut(t, "exec", "resume", "-last", "看看 Go 的文档")
	for _, want := range []string{"view_image, web.run\n", "\nweb search: live, only sqlite.test\n",
		"\nweb search: sqlite news (+1 more)\n succeeded in ", "s:\nSQLite News (https://sqlite.test/news)\nWrite-Ahead [31mLogging (https://sqlite.test/wal)\nkcodex\n3.99.0。\n"} {
		if !strings.Contains(on, want) {
			t.Errorf("stderr is missing %q:\n%s", want, on)
		}
	}
	if answer != "3.99.0。\n" || strings.ContainsAny(on, "\x1b\a") || strings.Contains(on, "3.99.0 is out") {
		t.Errorf("stdout %q, stderr:\n%q", answer, on)
	}
	for _, want := range []string{"\nweb search: https://go.dev/doc/\n failed in ", "error: https://go.dev/doc/ may not be opened: the user allows only these sites: sqlite.test\n"} {
		if !strings.Contains(after, want) {
			t.Errorf("stderr is missing %q:\n%s", want, after)
		}
	}
	ps, qs := s.Prompts(), s.Searches()
	if len(qs) != 1 || qs[0].Header.Get("Authorization") != "Bearer test-key" || qs[0].Header.Get("X-Team") != "lab" || qs[0].Settings.Filters == nil {
		t.Fatalf("the searches: %+v", qs)
	}
	for _, r := range s.Requests() {
		if r.Path == "/v1/alpha/search" && r.Query.Get("v") != "1" {
			t.Errorf("the search's query %v", r.Query)
		}
	}
	if !ps[0].ResponsesLite || !strings.Contains(ps[2].Input[len(ps[2].Input)-3].Output, "3.99.0 is out.") {
		t.Errorf("Lite %v; resumed, the request has %+v", ps[0].ResponsesLite, ps[2].Input)
	}
}

// TestDebugToolsWebRun: debug tools shows web.run where exec would give
// it: for a model asked over Responses Lite, at OpenAI's own address.
func TestDebugToolsWebRun(t *testing.T) {
	configHome(t, "web_search = \"cached\"\n", "")
	workDir(t)
	out, _ := execOut(t, "debug", "tools", "-disable", "read_only_commands", "gpt-6-luna")
	for _, want := range []string{"gpt-6-luna gets 5 tools", "\nweb (namespace, ", "\nweb.run (function)\n  Tool for accessing the internet.", "\n  - search_query array: "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%.600s", want, out)
		}
	}
}

// TestSearcher: who searches is the client the model is asked with, so
// the token is not fetched twice; and nobody, where the provider does not
// say it has the service, or speaks another API.
func TestSearcher(t *testing.T) {
	c := &codexapi.Client{}
	has := provider.Info{SupportsStandaloneWebSearch: true}
	if got := searcher(model.Streaming{Client: c}, has); got != kc.Searcher(c) {
		t.Errorf("over HTTP: %v", got)
	}
	if got := searcher(&model.WebSocket{Client: c}, has); got != kc.Searcher(c) {
		t.Errorf("over a WebSocket: %v", got)
	}
	for _, m := range []model.Model{model.Chat{Client: c}, modeltest.New(t)} {
		if got := searcher(m, has); got != nil {
			t.Errorf("%T: %v", m, got)
		}
	}
	if got := searcher(model.Streaming{Client: c}, provider.Info{}); got != nil {
		t.Errorf("a provider that does not say: %v", got)
	}
}

// What the printers say of web.run: the words of a search; its arguments,
// if there is nothing to say; the mode it is in, in the header.
func TestWebRunShown(t *testing.T) {
	c := webCall("call_1", `{"find":[{"ref_id":"turn1view0","pattern":"wal"}]}`)
	if got := describeItem(c); got != "web.run 'wal' in turn1view0" {
		t.Errorf("debug pipeline: %q", got)
	}
	if got := describeItem(webCall("call_1", `{"search_query":[{"q":"sqlite\u001b[2J\nnews"}]}`)); got != "web.run sqlite[2J news" {
		t.Errorf("a query for the terminal: %q", got)
	}
	if got := describeItem(webCall("call_1", `{}`)); got != "run {}" {
		t.Errorf("a call for nothing: %q", got)
	}
	spec := tools.WebRun().Spec()
	how := websearch.Config{Mode: websearch.Indexed, AllowedDomains: []string{"a.com"}}
	for want, ts := range map[string][]codexapi.Tool{"indexed, only a.com": {spec}, "": {{Type: "function", Name: "run"}}} {
		if got := searchHeader(ts, how); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := foundPages("A (a)\n\ue200cite\ue202turn0search0\ue201\nB (b)\n\ue200cite\ue202turn0search1\ue201\nA (a)\n\ue200cite\ue202turn0search2\ue201\n"); got != "A (a)\nB (b)" {
		t.Errorf("found twice: %q", got)
	}
	if got := foundPages("Fetched on …\n\nNothing\x1b[2J here"); got != "Fetched on …\n\nNothing[2J here" {
		t.Errorf("%q", got)
	}
}
