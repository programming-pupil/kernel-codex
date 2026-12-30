package session

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// searcher searches in memory, without a port: a server's half that
// Session.Searcher sees.
type searcher struct {
	answer func(ctx context.Context, n int, req codexapi.SearchRequest) (string, error)
	mu     sync.Mutex
	got    []codexapi.SearchRequest
}

func (s *searcher) Search(ctx context.Context, req codexapi.SearchRequest) (*codexapi.SearchReply, error) {
	s.mu.Lock()
	s.got = append(s.got, req)
	n := len(s.got)
	s.mu.Unlock()
	out, err := s.answer(ctx, n, req)
	if err != nil {
		return nil, err
	}
	return &codexapi.SearchReply{Output: out}, nil
}

func (s *searcher) asked() []codexapi.SearchRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]codexapi.SearchRequest(nil), s.got...)
}

// overWeb searches a small web, which keeps its references by session.
func overWeb() *searcher {
	w := &apitest.Web{Pages: []apitest.Page{{URL: "https://sqlite.test/news", Title: "News", Text: "3.99.0 is out."}}}
	return &searcher{answer: func(_ context.Context, n int, req codexapi.SearchRequest) (string, error) {
		return w.Reply(n, req).Output, nil
	}}
}

func failing(errs ...error) *searcher {
	return &searcher{answer: func(_ context.Context, n int, _ codexapi.SearchRequest) (string, error) {
		if n <= len(errs) && errs[n-1] != nil {
			return "", errs[n-1]
		}
		return "found", nil
	}}
}

// webRun is a session on the bundled catalog, where gpt-6-luna is asked
// over Responses Lite and gpt-5.5 is not, with web.run and s to ask.
func webRun(m *modeltest.Model, s Searcher) Config {
	cfg := catalogConfig(m)
	r := tools.MustRegistry(tools.WebRun())
	cfg.Engine.Tools, cfg.Engine.RunTool, cfg.Engine.RunCall = append(cfg.Engine.Tools, r.Specs()...), nil, r.RunCall
	cfg.Engine.Parallel = r.Parallel
	cfg.WebSearch, cfg.Searcher = websearch.Config{Mode: websearch.Cached}, s
	return cfg
}

func run(id, args string) codexapi.Item {
	it := modeltest.Call(id, "run", args)
	it.Namespace = "web"
	return it
}

const (
	lookFor = `{"search_query":[{"q":"news"}]}`
	openIt  = `{"open":[{"ref_id":"turn0search0"}]}`
)

// Lesson 64: what a search finds is a result like any other. It is in the
// request after the call and in the next turn's, and in the file; the
// search request says which session, model and turn, what the user allows,
// how much may come back, and what the user said.
func TestWebRunTurn(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(run("call_1", lookFor)), modeltest.Answer("3.99.0。"),
		modeltest.Calls(run("call_2", openIt)), modeltest.Answer("就这一句。"))
	web := overWeb()
	cfg := webRun(m, web)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	path := cfg.Rollout.Path()
	cfg.ID = "019b4a2e-0000-7000-8000-000000000038" // the file's
	s := Start(t.Context(), cfg)
	next(t, s)
	if done := turn(t, s, "最新是哪一版？"); done.Err != nil || done.Result.Requests != 2 {
		t.Fatalf("the first turn: %+v", done)
	}
	shutdownNow(t, s)
	s, _ = resume(t, path, webRun(m, web))
	if done := turn(t, s, "那一页写了什么？"); done.Err != nil || done.Result.Requests != 2 {
		t.Fatalf("resumed: %+v", done)
	}
	shutdownNow(t, s)

	ps := m.Prompts()
	if got, want := kinds(ps[2].Input), "developer user function_call function_call_output assistant user"; got != want {
		t.Fatalf("the next turn's request: %s, want %s", got, want)
	}
	found := ps[2].Input[3].Output
	if day := "Fetched on " + time.Now().Format(time.DateOnly) + "; "; !strings.HasPrefix(found, day) || !strings.Contains(found, "3.99.0 is out.") || !strings.Contains(found, "turn0search0") {
		t.Errorf("the next turn has\n%s", found)
	}
	if found != ps[1].Input[3].Output {
		t.Error("it changed on its way through the file")
	}
	// Read back, the session has its id, and the server its references.
	if got := lastOutput(ps[3].Input); !strings.Contains(got, "L0: 3.99.0 is out.") || strings.Contains(got, "invalid ref_id") {
		t.Errorf("a reference, resumed:\n%s", got)
	}
	for i, p := range ps[:4] {
		last := p.Tools[len(p.Tools)-1]
		if !p.ResponsesLite || last.Name != "web" || last.Tools[0].Name != "run" {
			t.Errorf("request %d: lite %v, the last tool %s", i+1, p.ResponsesLite, last.Name)
		}
	}

	got := web.asked()
	if len(got) != 2 {
		t.Fatalf("%d searches", len(got))
	}
	q := got[1]
	if q.ID != cfg.ID || q.Model != "gpt-6-luna" || q.MaxOutputTokens != 10_000 || q.Settings.ExternalWebAccess != false || q.Commands.Open[0].RefID != "turn0search0" {
		t.Errorf("the search request %+v", q)
	}
	if meta := q.Header.Get(codexapi.TurnMetadataHeader); len(q.Header) != 1 || !strings.Contains(meta, `"turn_id":"2"`) || !strings.Contains(meta, cfg.ID) {
		t.Errorf("its headers %v", q.Header)
	}
	if want := `[{"type":"message","role":"user","content":[{"type":"input_text","text":"最新是哪一版？"}]},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"3.99.0。"}]},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"那一页写了什么？"}]}]`; asJSON(t, q.Input) != want {
		t.Errorf("its input %s", asJSON(t, q.Input))
	}

	// Another id, as a fork has: the server does not know the reference,
	// and says so with a 200 OK. That is a failure, and the model reads
	// what to do. With something that was found beside it, it is none.
	other := &turnSearch{book: noAccount, server: web, how: cfg.WebSearch, id: "another"}
	out, err := other.search(t.Context(), codexapi.SearchCommands{Open: []codexapi.OpenPage{{RefID: "turn0search0"}}})
	const hint = "(A reference such as turn0search0 is known only in the session that found it. Open the page by its address instead.)"
	if err == nil || out != "" || !strings.HasPrefix(err.Error(), "the web search failed: Internal Error ()\n") || !strings.HasSuffix(err.Error(), "invalid ref_id argument\n\n"+hint) {
		t.Errorf("another session: %v\n%s", err, out)
	}
	out, err = other.search(t.Context(), codexapi.SearchCommands{Open: []codexapi.OpenPage{{RefID: "turn0search0"}, {RefID: "https://sqlite.test/news"}}})
	if err != nil || !strings.Contains(out, "Internal Error ()\n") || !strings.Contains(out, "L0: 3.99.0 is out.") || !strings.HasSuffix(out, hint+"\n") {
		t.Errorf("one of two: %v\n%s", err, out)
	}
}

func lastOutput(items []codexapi.Item) string { return items[len(items)-1].Output }

// One way to search for each model: web.run over Responses Lite, the
// server's web_search without. A call from before the switch still runs.
func TestWebRunOrHosted(t *testing.T) {
	names := func(ts []codexapi.Tool) string {
		var w []string
		for _, t := range ts {
			w = append(w, t.Name)
		}
		return strings.Join(w, " ")
	}
	cfg := webRun(nil, overWeb())
	crm := tools.Namespaced("web", "", tools.New(codexapi.Tool{Type: "function", Name: "mine"}, func(context.Context, struct{}) (string, error) { return "", nil }))
	cfg.Engine.Tools = append(cfg.Engine.Tools[:len(cfg.Engine.Tools)-1:len(cfg.Engine.Tools)-1], tools.MustRegistry(append(crm, tools.WebRun())...).Specs()...)
	before := asJSON(t, cfg.Engine.Tools)
	for _, tt := range []struct {
		model  string
		change func(*Config)
		want   string // the tools after lookup
		in     string // the namespace web, if it is there
	}{
		{"gpt-6-luna", func(*Config) {}, "lookup web", "mine run"},
		{"gpt-5.5", func(*Config) {}, "lookup web web_search", "mine"},
		{"gpt-6-luna", func(c *Config) { c.WebSearch.Mode = websearch.Disabled }, "lookup web", "mine"},
		{"gpt-6-luna", func(c *Config) { c.Searcher = nil }, "lookup web web_search", "mine"},
	} {
		c := cfg
		tt.change(&c)
		ts, err := c.ToolsFor(c.Lookup(tt.model))
		if err != nil || names(ts) != tt.want || names(ts[1].Tools) != tt.in {
			t.Errorf("%s: %s, web has %s, %v; want %s, %s", tt.model, names(ts), names(ts[1].Tools), err, tt.want, tt.in)
		}
	}
	withoutWebRun(slices.Clone(cfg.Engine.Tools))
	if asJSON(t, cfg.Engine.Tools) != before {
		t.Error("the config's own tools were changed")
	}

	m := modeltest.New(t, modeltest.Calls(run("call_1", lookFor)), modeltest.Answer("好。"))
	cfg = webRun(m, overWeb())
	cfg.Engine.ModelName = "gpt-5.5"
	s := Start(t.Context(), cfg)
	next(t, s)
	turn(t, s, "查一下")
	if got := lastOutput(m.Prompts()[1].Input); !strings.Contains(got, "3.99.0 is out.") {
		t.Errorf("a call to the one left out: %s", got)
	}
}

// What a search sends of the conversation: the user's last two messages
// and the model's words between them. Nothing of the tools' results, the
// instructions, what kcodex wrote for the user, or the pictures; a long
// text is cut in its middle.
func TestSearchTail(t *testing.T) {
	user := codexapi.UserMessage
	model := func(text string) codexapi.Item { return modeltest.Message("commentary", text) }
	developer := codexapi.Item{Type: "message", Role: "developer", Content: []codexapi.ContentPart{codexapi.TextPart("规矩")}}
	picture := codexapi.Item{Type: "message", Role: "user", Content: []codexapi.ContentPart{
		codexapi.TextPart("看这张图"), {Type: "input_image", ImageURL: "data:image/png;base64,AAAA"}}}
	call, output := modeltest.Call("c1", "read_file", `{"path":"secret"}`), codexapi.Item{Type: "function_call_output", CallID: "c1", Output: "密钥在这里"}
	long := strings.Repeat("长", 4000) // 12,000 bytes, 3,000 tokens
	for name, tt := range map[string]struct {
		input []codexapi.Item
		want  string
	}{
		"empty":         {nil, ""},
		"first message": {[]codexapi.Item{developer, user("一")}, "user:一"},
		"a round on":    {[]codexapi.Item{developer, user("一"), model("我看看"), call, output}, "user:一"},
		"second turn":   {[]codexapi.Item{developer, user("一"), model("我看看"), call, output, model("甲"), user("二"), model("再看看")}, "user:一 assistant:我看看 assistant:甲 user:二"},
		"third turn":    {[]codexapi.Item{user("一"), model("甲"), user("二"), model("乙"), user("三")}, "user:二 assistant:乙 user:三"},
		"greeted first": {[]codexapi.Item{model("你好"), user("一")}, "user:一"},
		"kcodex's own": {[]codexapi.Item{user("一"), model("甲"), user("<turn_aborted>\n停了\n</turn_aborted>"),
			user("<user_shell_command>\nls\n</user_shell_command>"), user("二")}, "user:一 assistant:甲 user:二"},
		"a picture": {[]codexapi.Item{picture}, "user:看这张图"},
	} {
		var got []string
		for _, it := range searchTail(tt.input) {
			got = append(got, it.Role+":"+it.Content[0].Text)
			if len(it.Content) != 1 || it.ID != "" || it.Phase != "" {
				t.Errorf("%s: %+v", name, it)
			}
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%s: %q, want %q", name, strings.Join(got, " "), tt.want)
		}
	}
	input := []codexapi.Item{user(long), model(strings.Repeat("甲", 1000)), model(long), model("丁"), user("二")}
	before := asJSON(t, input)
	tail := searchTail(input)
	if asJSON(t, input) != before {
		t.Error("the history was changed")
	}
	// 3,000 bytes are 750 tokens: 250 are left, and nothing after them.
	if len(tail) != 4 || len(tail[1].Content[0].Text) != 3000 || !strings.Contains(tail[2].Content[0].Text, "tokens truncated") || tail[3].Content[0].Text != "二" {
		t.Fatalf("%d messages: %.200s", len(tail), asJSON(t, tail))
	}
	for i, most := range []int{4100, 3000, 1100} {
		if n := len(tail[i].Content[0].Text); n > most || !utf8.ValidString(tail[i].Content[0].Text) {
			t.Errorf("message %d has %d bytes, more than %d", i, n, most)
		}
	}
}

// A search that failed is asked for again when the server had trouble or
// was not reached, after 0.2s, 0.4s…, four times at most; or when it said
// to wait so long. Not when it said no.
func TestSearchAgain(t *testing.T) {
	status := func(code int) error { return &codexapi.APIError{StatusCode: code, Message: "no"} }
	dropped := &url.Error{Op: "Post", URL: "https://api.test/v1/alpha/search", Err: io.EOF}
	for name, tt := range map[string]struct {
		errs     []error
		requests int
		fails    string // "": it is found
		hopeless bool
	}{
		"fine":             {nil, 1, "", false},
		"trouble, twice":   {[]error{status(500), dropped}, 3, "", false},
		"trouble, always":  {[]error{status(503), status(503), status(503), status(503), status(502)}, 5, "HTTP 502: no", false},
		"a rate limit":     {[]error{status(429)}, 1, "HTTP 429: no", false},
		"a bad request":    {[]error{status(400)}, 1, "HTTP 400: no", false},
		"no such service":  {[]error{status(404)}, 1, "HTTP 404: no", true},
		"not for this key": {[]error{status(403)}, 1, "HTTP 403: no", true},
		"not a reply":      {[]error{errors.New("not what was expected")}, 1, "not what was expected", false},
	} {
		synctest.Test(t, func(t *testing.T) {
			web := failing(tt.errs...)
			start := time.Now()
			out, err := (&turnSearch{book: noAccount, server: web, id: "s"}).search(t.Context(), codexapi.SearchCommands{})
			if n := len(web.asked()); n != tt.requests {
				t.Errorf("%s: %d requests, want %d", name, n, tt.requests)
			}
			if waited := time.Since(start); waited > 3300*time.Millisecond || (tt.requests > 1) != (waited > 0) {
				t.Errorf("%s: waited %v", name, waited)
			}
			if tt.fails == "" {
				if err != nil || !strings.HasSuffix(out, "found") {
					t.Errorf("%s: %q, %v", name, out, err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), "the web search failed: "+tt.fails) || strings.Contains(err.Error(), "do not try again") != tt.hopeless {
				t.Errorf("%s: %v", name, err)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		web := failing(&codexapi.APIError{StatusCode: 429, RetryAt: start.Add(20 * time.Second)})
		if _, err := (&turnSearch{book: noAccount, server: web}).search(t.Context(), codexapi.SearchCommands{}); err != nil || time.Since(start) != 20*time.Second {
			t.Errorf("told to wait: %v after %v", err, time.Since(start))
		}
		start = time.Now()
		web = failing(&codexapi.APIError{StatusCode: 429, RetryAt: start.Add(time.Hour), Message: "slow down"})
		if _, err := (&turnSearch{book: noAccount, server: web}).search(t.Context(), codexapi.SearchCommands{}); err == nil || time.Since(start) != 0 || !strings.Contains(err.Error(), "slow down") {
			t.Errorf("told to wait an hour: %v after %v", err, time.Since(start))
		}
	})
}

// A server that never answers holds a call for a minute; a page of HTML
// in place of an error is cut.
func TestSearchTimeoutAndLongError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		silent := &searcher{answer: func(ctx context.Context, _ int, _ codexapi.SearchRequest) (string, error) {
			<-ctx.Done()
			return "", &url.Error{Op: "Post", URL: "https://api.test/v1/alpha/search", Err: ctx.Err()}
		}}
		start := time.Now()
		_, err := (&turnSearch{book: noAccount, server: silent}).search(t.Context(), codexapi.SearchCommands{})
		if err == nil || err.Error() != "the web search failed: no answer within 1m0s" || time.Since(start) != time.Minute || len(silent.asked()) != 1 {
			t.Errorf("%v after %v, %d requests", err, time.Since(start), len(silent.asked()))
		}
	})
	for i := range 3 { // so that the cut falls everywhere in a character
		page := &codexapi.APIError{StatusCode: http.StatusBadRequest, Message: strings.Repeat("a", i) + strings.Repeat("页", 5000)}
		_, err := (&turnSearch{book: noAccount, server: failing(page)}).search(t.Context(), codexapi.SearchCommands{})
		if msg := err.Error(); len(msg) > 1024+len("the web search failed: ") || !utf8.ValidString(msg) || !strings.HasSuffix(msg, "页… [truncated]") {
			t.Errorf("%d bytes: …%s", len(msg), msg[max(0, len(msg)-40):])
		}
	}
}

// The user stops the turn while it searches: the request ends, and the
// call has the engine's answer.
func TestSearchStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ended := make(chan error, 1)
		silent := &searcher{answer: func(ctx context.Context, _ int, _ codexapi.SearchRequest) (string, error) {
			<-ctx.Done()
			ended <- ctx.Err()
			return "", ctx.Err()
		}}
		m := modeltest.New(t, modeltest.Calls(run("call_1", lookFor)))
		s := Start(t.Context(), webRun(m, silent))
		next(t, s)
		begin(t, s, "查一下")
		time.Sleep(3 * time.Second)
		synctest.Wait()
		submitOp(t, s, Interrupt{})
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Errorf("the search ended with %v", err)
		}
		synctest.Wait()
		if got := lastItem(s, 2); !strings.HasPrefix(got, "aborted by user after 3") {
			t.Errorf("the model reads %q", got)
		}
		shutdownNow(t, s)
	})
}

// Two calls in one reply search at the same time.
func TestSearchesRunTogether(t *testing.T) {
	var both sync.WaitGroup
	both.Add(2)
	web := &searcher{answer: func(context.Context, int, codexapi.SearchRequest) (string, error) {
		both.Done()
		both.Wait() // neither comes back before the other is here
		return "found", nil
	}}
	m := modeltest.New(t, modeltest.Calls(run("call_1", lookFor), run("call_2", lookFor)), modeltest.Answer("好。"))
	s := Start(t.Context(), webRun(m, web))
	next(t, s)
	if done := turn(t, s, "查两样"); done.Err != nil || done.Result.Requests != 2 {
		t.Errorf("%+v", done)
	}
}

// Where only some sites are allowed, a call to another goes nowhere, and
// the filters go with every search.
func TestSearchAllowedSites(t *testing.T) {
	web := overWeb()
	s := &turnSearch{book: noAccount, server: web, how: websearch.Config{Mode: websearch.Live, AllowedDomains: []string{"sqlite.test"}}}
	if _, err := s.search(t.Context(), codexapi.SearchCommands{Open: []codexapi.OpenPage{{RefID: "https://go.dev/doc/"}}}); err == nil || len(web.asked()) != 0 {
		t.Errorf("another site: %v, %d requests", err, len(web.asked()))
	}
	if _, err := s.search(t.Context(), codexapi.SearchCommands{SearchQuery: []codexapi.SearchQuery{{Q: "news"}}}); err != nil || web.asked()[0].Settings.Filters.AllowedDomains[0] != "sqlite.test" {
		t.Errorf("a search: %v, %+v", err, web.asked())
	}
}

// What the model reads of what was found: the day, then the text, cut to
// what it keeps of a tool's output though the server counts characters. It is
// cut once, as it goes into the history (Lesson 91).
func TestSearchForModel(t *testing.T) {
	forModel := func(found string, tokens int64) string {
		t.Helper()
		got, err := forModel(time.Now().Format(time.DateOnly), found)
		if err != nil {
			t.Error(err)
		}
		its, _ := throughGate([]codexapi.Item{{Type: "function_call_output", CallID: "c", Output: got}}, excerpt.InTokens(tokens))
		return its[0].Output
	}
	day := "Fetched on " + time.Now().Format(time.DateOnly) + `; "today" and "ago" below count from that day.` + "\n\n"
	if got := forModel("found\n", 100); got != day+"found\n" {
		t.Errorf("%q", got)
	}
	if got := forModel(" \n", 100); got != "Nothing was found." {
		t.Errorf("%q", got)
	}
	english, chinese := strings.Repeat("a", 40_000)+"...", strings.Repeat("页", 40_000)+"..."
	if got := forModel(english, 10_000); got != day+english {
		t.Errorf("a full reply is cut: %d bytes", len(got))
	}
	if got := forModel(chinese, 10_000); len(got) > 48_200 || !utf8.ValidString(got) || !strings.Contains(got, day) || !strings.HasPrefix(got, "Warning: truncated output (original token count: ") || strings.Count(got, "runcated") != 2 || !strings.HasSuffix(got, "页...") {
		t.Errorf("%d bytes: %.120q", len(got), got)
	}
	for policy, want := range map[models.TruncationPolicy]int64{{}: 10_000, {Mode: models.Tokens, Limit: 500}: 500, {Mode: models.Bytes, Limit: 40_000}: 10_000} {
		if got := tokensOf(policy); got != want {
			t.Errorf("%+v: %d, want %d", policy, got, want)
		}
	}
}
