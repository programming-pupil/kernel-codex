package kcodex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/provider"
)

// place is a provider a session may go on with: a server, and what kcodex knows of it.
type place struct {
	id   string
	info provider.Info
	api  *apitest.Server
}

func official(t *testing.T, replies ...modeltest.Reply) place {
	return place{provider.OpenAI, provider.BuiltIn("")[provider.OpenAI], apitest.New(t, replies...)}
}

func overChat(t *testing.T, replies ...modeltest.Reply) place {
	p := place{"house", provider.Info{Name: "House", WireAPI: "chat"}, apitest.New(t, replies...)}
	p.api.Chat()
	return p
}

func ollama(t *testing.T, replies ...modeltest.Reply) place {
	p := place{provider.Ollama, provider.BuiltIn("")[provider.Ollama], apitest.New(t, replies...)}
	p.api.Ollama()
	return p
}

// at is an Agent that goes to p, set up as exec sets one up.
func (p place) at(t *testing.T, dir string, set func(*kcodex.Config)) *kcodex.Agent {
	t.Helper()
	client := &codexapi.Client{BaseURL: p.api.URL(), APIKey: "test"}
	cfg := kcodex.Config{Model: model.Streaming{Client: client}, ModelName: "gpt-6-luna", SessionsDir: dir, MaxRetries: -1,
		Provider: p.id, NoCompaction: !p.info.Compacts(p.id), NotRead: p.info.NotRead(p.id)}
	if p.info.Chat() {
		cfg.Model = model.Chat{Client: client}
	}
	if len(p.info.SearchModes([]kcodex.WebSearchMode{kcodex.WebSearchLive})) > 1 {
		cfg.WebSearch = kcodex.WebSearch{Mode: kcodex.WebSearchLive}
	}
	if set != nil {
		set(&cfg)
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// inputs are the inputs of the requests p had, as they came.
func (p place) inputs(t *testing.T) (all [][]json.RawMessage) {
	t.Helper()
	for _, r := range p.api.Requests() {
		var body struct{ Input []json.RawMessage }
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		all = append(all, body.Input)
	}
	return all
}

// orderDesk gives the model a tool in a namespace, and one that takes text.
func orderDesk(cfg *kcodex.Config) {
	refund := kcodex.NewTool(kcodex.FunctionTool("refund", "退款", []byte(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)),
		func(_ context.Context, a struct{ ID string }) (string, error) { return "已退 " + a.ID, nil })
	cfg.Tools = append(kcodex.Namespaced("orders", "订单", refund),
		kcodex.NewFreeform(kcodex.CustomTool("note", "记一笔", nil), func(_ context.Context, text string) (string, error) { return "记下了：" + text, nil }))
}

func inOrders(it codexapi.Item) codexapi.Item {
	it.Namespace = "orders"
	return it
}

// hears runs a turn, and returns what the user hears of the provider.
func hears(t *testing.T, s *kcodex.Session, in kcodex.Input) (moved []kcodex.Moved, not []kcodex.NotRead) {
	t.Helper()
	if _, err := s.RunInput(t.Context(), in, kcodex.SettingsUpdate{}, func(ev kcodex.Event) {
		switch ev := ev.(type) {
		case kcodex.Moved:
			moved = append(moved, ev)
		case kcodex.NotRead:
			not = append(not, ev)
		}
	}); err != nil {
		t.Fatal(err)
	}
	return moved, not
}

// TestMovedThereAndBack: a session begins with OpenAI, goes on over Chat Completions with
// somebody else, and comes back. Each server takes each request, and holds it to its own terms;
// what was done with the first is there for the second in words it knows; and back at the first
// its own part of the conversation is what it was, byte for byte. The file only grows.
func TestMovedThereAndBack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	first := official(t,
		modeltest.Items(modeltest.Reasoning("gpt-6-luna"), modeltest.Search("退款 几天到账"), inOrders(modeltest.Call("c1", "refund", `{"id":"A1042"}`)), modeltest.CustomCall("c2", "note", "A1042 退了\n")),
		modeltest.Answer("退好了。"))
	s := first.at(t, dir, orderDesk).Start(t.Context())
	open := kcodex.Context{Key: "open_file", Text: "orders.csv"}
	if moved, not := hears(t, s, kcodex.Input{kcodex.InputContext(open), kcodex.InputText("退 A1042")}); moved != nil || not != nil {
		t.Errorf("a session that has been nowhere: %+v, %+v", moved, not)
	}
	id := s.ID()
	leave := func(s *kcodex.Session) (file []byte) {
		t.Helper()
		path := s.RolloutPath()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		file, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	goOn := func(p place) *kcodex.Session {
		t.Helper()
		s, err := p.at(t, dir, orderDesk).ResumeID(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	file := leave(s)

	thought := codexapi.Item{Type: "reasoning", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "再退一单"}}}
	house := overChat(t, modeltest.Items(thought, modeltest.Call("functions.orders__refund:0", "orders__refund", `{"id":"B7"}`)), modeltest.Answer("B7 也退了。"))
	s = goOn(house)
	moved, not := hears(t, s, kcodex.Input{kcodex.InputText("再退 B7")})
	want := kcodex.Moved{From: "openai", To: "house", Thoughts: 1,
		Rewritten: dialect.Tally{dialect.Namespaces: 1, dialect.CustomTools: 1, dialect.WebSearches: 1, dialect.LoneOutputs: 1}}
	if got := fmt.Sprintf("%+v", moved); got != fmt.Sprintf("%+v", []kcodex.Moved{want}) || not != nil {
		t.Errorf("moved: %s, %+v; want %+v", got, not, want)
	}
	var lines []string
	for _, m := range house.api.ChatRequests()[1].Messages {
		line := m.Role + ": " + m.Text()
		for _, c := range m.ToolCalls {
			line += " [" + c.Function.Name + " " + c.Function.Arguments + "]"
		}
		lines = append(lines, line)
	}
	for _, want := range []string{"user: <external_open_file>", `[orders__refund {"id":"A1042"}]`, "tool: 已退 A1042", `[note {"input":"A1042 退了\n"}]`, "tool: 记下了：A1042 退了", "退款 几天到账", "tool: The web was searched for", "assistant: 退好了。",
		`[orders__refund {"id":"B7"}]`, "tool: 已退 B7"} {
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, want) }) {
			t.Errorf("the other one was not told %q; it was told\n%s", want, strings.Join(lines, "\n"))
		}
	}
	longer := leave(s)
	if !bytes.HasPrefix(longer, file) {
		t.Error("what the file had is changed")
	}

	back := official(t, modeltest.Answer("一共两单。"))
	s = goOn(back)
	moved, not = hears(t, s, kcodex.Input{kcodex.InputText("一共退了几单？")})
	want = kcodex.Moved{From: "house", To: "openai", Rewritten: dialect.Tally{}, Thoughts: 1}
	if got := fmt.Sprintf("%+v", moved); got != fmt.Sprintf("%+v", []kcodex.Moved{want}) || not != nil {
		t.Errorf("moved back: %s, %+v; want %+v", got, not, want)
	}
	was, is := first.inputs(t)[1], back.inputs(t)[0]
	if len(is) < len(was) {
		t.Fatalf("%d items, of %d before", len(is), len(was))
	}
	for i, it := range was {
		if !bytes.Equal(it, is[i]) {
			t.Errorf("item %d is\n%s\nwas\n%s", i, is[i], it)
		}
	}
	if !bytes.HasPrefix(leave(s), longer) {
		t.Error("what the file had is changed")
	}
}

// TestMovedBackFromOllama: what a model thought there comes with its words where OpenAI's thoughts
// are sealed. OpenAI's server, when the session comes back, is not sent that, and nothing is
// refused: its own thought is there, and all before the move as it was.
func TestMovedBackFromOllama(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	mine := modeltest.Reasoning("gpt-6-luna")
	first := official(t, modeltest.Items(mine, modeltest.Message("final_answer", "一。")), modeltest.Answer("三。"))
	s := first.at(t, dir, nil).Start(t.Context())
	run(t, s, "一")
	id := s.ID()
	thought := codexapi.Item{Type: "reasoning", ID: "rs_1", Content: []codexapi.ContentPart{{Type: "reasoning_text", Text: "先想想。"}}}
	for _, p := range []place{ollama(t, modeltest.Items(thought, modeltest.Message("final_answer", "二。"))), first} {
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		var err error
		if s, err = p.at(t, dir, nil).ResumeID(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		moved, not := hears(t, s, kcodex.Input{kcodex.InputText("接着")})
		want := map[string]int{provider.OpenAI: 1}[p.id]
		if len(moved) != 1 || len(moved[0].Rewritten) != 0 || moved[0].Thoughts != want || not != nil {
			t.Errorf("to %s: %+v, %+v", p.id, moved, not)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	in := first.inputs(t)
	if len(in) != 2 {
		t.Fatalf("%d requests, want 2: one was refused", len(in))
	}
	for i, it := range in[0] {
		if !bytes.Equal(it, in[1][i]) {
			t.Errorf("item %d is\n%s\nwas\n%s", i, in[1][i], it)
		}
	}
	var all string
	for _, it := range in[1] {
		all += string(it)
	}
	if !strings.Contains(all, mine.EncryptedContent) || strings.Contains(all, "先想想") || !strings.Contains(all, "二。") {
		t.Errorf("OpenAI's was sent\n%s", all)
	}
}

// TestMovedToOllama: the same with a server that speaks Responses, and leaves out some of what
// it is sent without a word. For what kcodex knows of it, the model gets to hear of all that was
// done; the server is not made to refuse anything first.
func TestMovedToOllama(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	first := official(t, modeltest.Items(modeltest.Search("退款 几天到账"), modeltest.Message("final_answer", "三天。")))
	s := first.at(t, dir, func(cfg *kcodex.Config) { cfg.DeveloperInstructions = "回答只用一句话。" }).Start(t.Context())
	run(t, s, "退款几天到账？")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	local := ollama(t, modeltest.Answer("搜过。"))
	s, err := local.at(t, dir, func(cfg *kcodex.Config) { cfg.DeveloperInstructions = "回答只用一句话。" }).ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	moved, not := hears(t, s, kcodex.Input{kcodex.InputText("你搜的是什么词？")})
	if len(moved) != 1 || moved[0].Rewritten.String() != "1 web search" || not != nil {
		t.Errorf("moved: %+v, %+v", moved, not)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(local.api.Heard()[0], "\n")
	for _, want := range []string{"回答只用一句话。", "call web_search: {", `"query":"退款 几天到账"`, "assistant: 三天。", "user: 你搜的是什么词？"} {
		if !strings.Contains(got, want) {
			t.Errorf("the model did not hear %q; it heard\n%s", want, got)
		}
	}
}

// TestMovedToNobodyKnowsWhom: a server that kcodex knows nothing of says what it does not read, one
// kind after another. Each is heard of once, the turn goes on, and the next one goes through at
// once.
func TestMovedToNobodyKnowsWhom(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	effort := "low"
	sol := func(cfg *kcodex.Config) { // asked through Responses Lite, and told of its effort on the way
		cfg.ModelName, cfg.Effort, cfg.WebSearch = "gpt-6.2-sol", effort, kcodex.WebSearch{}
		orderDesk(cfg)
	}
	first := official(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	s := first.at(t, dir, sol).Start(t.Context())
	run(t, s, "第一问")
	if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Effort: kcodex.Value("high")}); err != nil {
		t.Fatal(err)
	}
	run(t, s, "第二问")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	effort = "high"
	next := ollama(t, modeltest.Answer("三。"), modeltest.Answer("四。"))
	next.id, next.info = "gw", provider.Info{Name: "Gateway", BaseURL: "https://gw.test/v1"}
	s, err := next.at(t, dir, sol).ResumeID(t.Context(), s.ID())
	if err != nil {
		t.Fatal(err)
	}
	_, not := hears(t, s, kcodex.Input{kcodex.InputText("第三问")})
	var kinds []string
	for _, n := range not {
		kinds = append(kinds, fmt.Sprint(n.N, " ", n.Kind, ": ", n.Err))
	}
	if len(not) != 2 || kinds[0] != `1 tool_lists: HTTP 400 invalid_request_error: input[0]: unknown input item type: "additional_tools"` || not[1].Kind != dialect.Efforts {
		t.Errorf("it said of %q", kinds)
	}
	if n := len(next.api.Requests()); n != 3 {
		t.Errorf("%d requests, want 2 refused and 1 taken", n)
	}
	if moved, not := hears(t, s, kcodex.Input{kcodex.InputText("第四问")}); moved != nil || not != nil || len(next.api.Requests()) != 4 {
		t.Errorf("the turn after: %+v, %+v, %d requests", moved, not, len(next.api.Requests()))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	last := next.api.Requests()[3]
	var body codexapi.ResponsesRequest
	if err := json.Unmarshal(last.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Reasoning == nil || body.Reasoning.Effort != "high" || len(body.Tools) == 0 || last.Header.Get(codexapi.ResponsesLiteHeader) != "" {
		t.Errorf("effort %+v, %d tools, Lite %q", body.Reasoning, len(body.Tools), last.Header.Get(codexapi.ResponsesLiteHeader))
	}
}
