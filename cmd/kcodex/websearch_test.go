package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// execOut runs kcodex with args, which must succeed, and returns what it
// writes.
func execOut(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(args, &out, &errs); code != 0 {
		t.Fatalf("%q: exit code = %d, stderr: %s", args, code, errs.String())
	}
	return out.String(), errs.String()
}

// TestExecWebSearch: exec against a server that speaks HTTP. The model
// may search only if the user says so; the request then has the tool as
// config.toml describes it, and goes the plain way, for the server takes
// no such tool in Responses Lite. Each search shows, where it came.
// Resumed without web search, the session's search stays behind.
func TestExecWebSearch(t *testing.T) {
	s := apitest.New(t, modeltest.Answer("不知道。"),
		modeltest.Items(modeltest.Search("sqlite latest version", "sqlite releaselog"), modeltest.OpenPage("https://sqlite.org/changes.html"),
			modeltest.Message("final_answer", "3.55.0。")),
		modeltest.Answer("刚才说过，3.55.0。"))
	configHome(t, "model = \"gpt-6.2-sol\"\nopenai_base_url = \""+s.URL()+"\"\n[tools.web_search]\ncontext_size = \"low\"\nallowed_domains = [\"sqlite.org\"]\n", "")
	t.Setenv("OPENAI_API_KEY", "test-key")
	workDir(t)

	_, off := execOut(t, "exec", "SQLite 最新是哪一版？")
	answer, on := execOut(t, "exec", "-c", "web_search=live", "SQLite 最新是哪一版？")
	_, after := execOut(t, "exec", "resume", "-last", "再说一次")
	ps := s.Prompts()
	if strings.Contains(off, "web search") || !ps[0].ResponsesLite {
		t.Errorf("web_search not set: Lite %v, stderr:\n%s", ps[0].ResponsesLite, off)
	}
	last := ps[1].Tools[len(ps[1].Tools)-1]
	if ps[1].ResponsesLite || last.WebSearch == nil || !*last.WebSearch.ExternalWebAccess ||
		last.WebSearch.SearchContextSize != "low" || last.WebSearch.Filters.AllowedDomains[0] != "sqlite.org" {
		t.Errorf("web_search = live: Lite %v, the last tool %+v", ps[1].ResponsesLite, last.WebSearch)
	}
	for _, want := range []string{"view_image, web_search\n", "\nweb search: live, only sqlite.org\n",
		"\nweb search: sqlite latest version (+1 more)\nweb search: https://sqlite.org/changes.html\nkcodex\n"} {
		if !strings.Contains(on, want) {
			t.Errorf("stderr is missing %q:\n%s", want, on)
		}
	}
	if answer != "3.55.0。\n" {
		t.Errorf("stdout: %q", answer)
	}
	if strings.Contains(after, "web search") || !ps[2].ResponsesLite || len(ps[2].Input) < 4 {
		t.Errorf("resumed without: Lite %v, %d items, stderr:\n%s", ps[2].ResponsesLite, len(ps[2].Input), after)
	}
	for _, it := range ps[2].Input {
		if it.Type == "web_search_call" {
			t.Errorf("resumed without web search, the request has the search")
		}
	}
}

// TestExecWebSearchProvider: a provider that cannot do what web_search
// asks for: a warning says what is done instead, and an admin's list
// holds there too.
func TestExecWebSearchProvider(t *testing.T) {
	const gw = "model = \"m\"\nmodel_provider = \"gw\"\nweb_search = \"live\"\n[model_providers.gw]\nname = \"Gateway\"\nbase_url = \"http://127.0.0.1:1/v1\"\n"
	for _, tt := range []struct {
		name, user, required string
		mode                 string // as the request has it; "": no tool
		warning              string
	}{
		{"it can", gw, "", "live", ""},
		{"no pages", gw + "capabilities = { external_web_access = false }\n", "", "cached",
			`web_search = "live": provider gw fetches no pages for it: using "cached"`},
		{"no search", gw + "capabilities = { web_search = false }\n", "", "",
			`web_search = "live" is ignored: provider gw has no web search that may be used`},
		{"no pages, and only they are allowed", gw + "capabilities = { external_web_access = false }\n",
			"allowed_web_search_modes = [\"live\"]\n", "", `web_search = "live" is ignored: provider gw has no web search that may be used`},
		{"Chat Completions", gw + "wire_api = \"chat\"\n", "", "", `web_search = "live" is ignored: provider gw`},
		{"an admin says no", gw, "allowed_web_search_modes = []\n", "", `web_search = "live" (user `},
	} {
		t.Run(tt.name, func(t *testing.T) {
			configHome(t, tt.user, "")
			if tt.required != "" {
				requirements(t, tt.required)
			}
			m := modeltest.New(t, modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			_, stderr := execOut(t, "exec", "你好")
			mode := ""
			for _, line := range strings.Split(stderr, "\n") {
				if rest, ok := strings.CutPrefix(line, "web search: "); ok {
					mode = rest
				}
			}
			ts := m.Prompts()[0].Tools
			if hosted := ts[len(ts)-1].Hosted(); hosted != (tt.mode != "") || mode != tt.mode {
				t.Errorf("web_search sent: %v; the header says %q, want %q", hosted, mode, tt.mode)
			}
			if tt.warning != "" && !strings.Contains(stderr, "kcodex: warning: "+tt.warning) || tt.warning == "" && strings.Contains(stderr, "warning: web_search") {
				t.Errorf("want the warning %q:\n%s", tt.warning, stderr)
			}
		})
	}
}

// TestDebugToolsWebSearch: debug tools shows web_search as exec sends it,
// with the few bytes it is there: its description is the server's. The
// model is one that is not asked over Responses Lite: the server's own
// tools are for those.
func TestDebugToolsWebSearch(t *testing.T) {
	configHome(t, "web_search = \"cached\"\n", "")
	workDir(t)
	out, _ := execOut(t, "debug", "tools", "-disable", "read_only_commands", "gpt-5.5")
	for _, want := range []string{"gpt-5.5 gets 4 tools", "\nweb_search (web_search, 49 bytes)\n  the server's own: ", "in tokens you pay for\n  cached\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	execOut(t, "exec", "-m", "gpt-5.5", "你好")
	js, _ := execOut(t, "debug", "tools", "-json", "gpt-5.5")
	if sent := m.Prompts()[0].Tools; !strings.Contains(js, `"external_web_access": false`) || !sent[len(sent)-1].Hosted() {
		t.Errorf("debug tools -json:\n%s\nexec sends %+v", js, sent)
	}
}

// TestSearchLine: the header's words for each mode.
func TestSearchLine(t *testing.T) {
	yes, no := true, false
	for want, ws := range map[string]codexapi.WebSearch{
		"live":                    {ExternalWebAccess: &yes},
		"cached":                  {ExternalWebAccess: &no},
		"indexed":                 {ExternalWebAccess: &yes, IndexedWebAccess: &yes},
		"live, only a.com, b.com": {Filters: &codexapi.WebSearchFilters{AllowedDomains: []string{"a.com", "b.com"}}},
	} {
		if got := searchLine([]codexapi.Tool{{Type: "function", Name: "f"}, codexapi.HostedWebSearch(ws)}); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := searchLine([]codexapi.Tool{{Type: "function", Name: "web_search"}}); got != "" {
		t.Errorf("a function of that name: %q", got)
	}
}
