// Package modeltest is a fake model for tests. It answers from a script
// written in the test, not from the network: no key, nothing to pay for,
// the same reply every time, and replies a real model would hardly ever
// give on cue (a tool that does not exist, a stream cut in half, a 429).
// Like the real API, it refuses a prompt whose calls and results do not
// pair up, with the same 400.
//
// Codex's test helpers do the same jobs (core/tests/common/responses.rs):
// sse and the ev_* functions write replies, mount_sse_sequence answers in
// order, mount_response_handler answers by what was asked, and
// validate_request_body_invariants checks every request. Codex fakes the
// model one level down, as an HTTP server on a local port; this fake sits
// behind the model.Model interface and needs no port at all.
package modeltest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// Reply is one scripted reply.
type Reply struct {
	// Err, if set, is what Stream returns instead of a reply: an HTTP error
	// such as a 429 (*codexapi.APIError), or a connection that failed.
	Err error
	// Events are what Recv returns, in order, before io.EOF. Leave out
	// Completed and the stream is cut short.
	Events []codexapi.Event
	// End, if set, is what Recv returns after the events, in place of
	// io.EOF: an error that came inside the stream (*codexapi.StreamError),
	// a stream gone quiet (codexapi.ErrIdleTimeout). Lesson 15.
	End error
	// Gate, if set, holds the reply before event GateAt until the test
	// opens it (Hold). Lesson 17.
	Gate   *Gate
	GateAt int
	// Header, if set, are the headers of the reply's 200 OK: apitest
	// sends them; the fake model keeps the turn's sticky routing token
	// from them (codexapi.TurnStateHeader), as the HTTP client does.
	// Lesson 30.
	Header http.Header
}

// Model is the fake. Make one with New or NewFunc.
type Model struct {
	t      testing.TB
	script []Reply                           // New: the replies, in order
	choose func(n int, p model.Prompt) Reply // NewFunc

	mu      sync.Mutex
	prompts []model.Prompt
	metas   []*model.Metadata // each prompt's Meta (Lesson 30)
	tokens  []string          // the sticky routing token each prompt carried (Lesson 30)
	keys    []string          // each prompt's CacheKey (Lesson 77)
	used    int               // replies of the script handed out
}

// New returns a fake that answers prompts with the replies, in order. A
// prompt with no reply left is a test failure, and so is a reply never
// asked for: the engine sent more requests, or fewer, than the test says.
// A prompt the API would refuse uses no reply.
func New(t testing.TB, replies ...Reply) *Model {
	t.Helper()
	m := &Model{t: t, script: replies}
	t.Cleanup(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if left := len(m.script) - m.used; left > 0 {
			t.Errorf("modeltest: %d of %d scripted replies were never asked for", left, len(m.script))
		}
	})
	return m
}

// NewFunc returns a fake that works out each reply from the prompt; n is
// 1 for the first prompt, 2 for the second, and so on.
func NewFunc(t testing.TB, reply func(n int, p model.Prompt) Reply) *Model {
	return &Model{t: t, choose: reply}
}

// Stream implements model.Model: it keeps a copy of the prompt, checks it
// the way the real API would, then plays back the next reply.
func (m *Model) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, clonePrompt(p))
	m.metas = append(m.metas, cloneMeta(p.Meta))
	var token string
	if p.TurnState != nil {
		token = p.TurnState.Token()
	}
	m.tokens = append(m.tokens, token)
	m.keys = append(m.keys, p.CacheKey)
	n := len(m.prompts)
	m.mu.Unlock()

	// The real API checks the input before the model sees it, and refuses
	// it with a 400. So does the fake, with the same words.
	if err := PairingError(p.Input); err != nil {
		return nil, err
	}
	if err := SealedError(p.Model, p.Input); err != nil { // Lesson 102
		return nil, err
	}
	if se := SearchError(p.Input, p.Tools); se != nil { // Lesson 63
		return &stream{ctx: ctx, end: se}, nil
	}

	var r Reply
	if m.choose != nil {
		r = m.choose(n, p)
	} else {
		m.mu.Lock()
		if m.used == len(m.script) {
			m.mu.Unlock()
			m.t.Errorf("modeltest: prompt %d has no reply: the script has %d", n, len(m.script))
			return nil, fmt.Errorf("modeltest: prompt %d has no reply", n)
		}
		r = m.script[m.used]
		m.used++
		m.mu.Unlock()
	}
	if r.Err != nil {
		return nil, r.Err
	}
	if token := r.Header.Get(codexapi.TurnStateHeader); token != "" && p.TurnState != nil {
		p.TurnState.Keep(token) // as the client does with a 200 OK's
	}
	events := slices.Clone(r.Events)
	// What the headers say comes first, as the client hands it out: the
	// model that wrote the reply (Lesson 36), the catalog's version (Lesson
	// 34). The gate counts the script's events only.
	var first []codexapi.Event
	if m := r.Header.Get(codexapi.ServerModelHeader); m != "" {
		first = append(first, codexapi.ServerModel{Model: m})
	}
	if etag := r.Header.Get(codexapi.ModelsETagHeader); etag != "" {
		first = append(first, codexapi.ModelsETag{ETag: etag})
	}
	return &stream{ctx: ctx, first: first, events: events, end: r.End, gate: r.Gate, gateAt: r.GateAt}, nil
}

// Prompts returns a copy of every prompt received so far, refused ones
// included, oldest first: what the model reads, so without Meta,
// TurnState and CacheKey, which the model never sees, and which differ
// from run to run. Metas, TurnStates and CacheKeys have them.
func (m *Model) Prompts() []model.Prompt {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.Prompt, len(m.prompts))
	for i, p := range m.prompts {
		out[i] = clonePrompt(p)
	}
	return out
}

// TurnStates returns the sticky routing token every prompt received so
// far carried, in the order of Prompts: "" for none. Lesson 30.
func (m *Model) TurnStates() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.tokens)
}

// CacheKeys returns the CacheKey of every prompt received so far, in the
// order of Prompts: "" for none. Lesson 77.
func (m *Model) CacheKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.keys)
}

// Metas returns a copy of the Meta of every prompt received so far, in
// the order of Prompts: nil for a prompt that had none. Lesson 30.
func (m *Model) Metas() []*model.Metadata {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*model.Metadata, len(m.metas))
	for i, md := range m.metas {
		out[i] = cloneMeta(md)
	}
	return out
}

func cloneMeta(md *model.Metadata) *model.Metadata {
	if md == nil {
		return nil
	}
	c := *md
	c.Extra = maps.Clone(md.Extra)
	return &c
}

type stream struct {
	ctx    context.Context
	first  []codexapi.Event // before the script's events: the catalog's ETag (Lesson 34)
	events []codexapi.Event
	end    error // in place of io.EOF, if set
	gate   *Gate // held before event gateAt, the sent'th
	gateAt int
	sent   int
}

func (s *stream) Recv() (codexapi.Event, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.first) > 0 {
		ev := s.first[0]
		s.first = s.first[1:]
		return ev, nil
	}
	if s.gate != nil && s.sent == s.gateAt {
		if err := s.gate.Pass(s.ctx); err != nil {
			return nil, err
		}
		s.gate = nil
	}
	if len(s.events) == 0 {
		if s.end != nil {
			return nil, s.end
		}
		return nil, io.EOF
	}
	ev := s.events[0]
	s.events = s.events[1:]
	s.sent++
	return ev, nil
}

func (s *stream) Close() error {
	s.first, s.events = nil, nil
	return nil
}

// PairingError holds an input to the API's rule: every function_call needs
// a function_call_output with its call_id, and every output needs its call.
// It returns the 400 the OpenAI API sends back, word for word, or nil.
//
// Lesson 56: a custom_tool_call needs its custom_tool_call_output the same
// way, and the words then say "custom tool call". The API was seen to take
// a function_call_output for a custom_tool_call; so does this.
//
// Lesson 65: a tool_search_call needs its tool_search_output, and the
// words then say "tool search". They were not seen here: a call without
// its output is in Codex issue 31053, an output without its call in issue
// 6681 of UKGovernmentBEIS/inspect_ai.
func PairingError(input []codexapi.Item) error {
	calls, outputs := map[string]bool{}, map[string]bool{}
	for _, it := range input {
		switch {
		case it.IsToolCall():
			calls[it.CallID] = true
		case it.IsToolOutput():
			outputs[it.CallID] = true
		}
	}
	for _, it := range input {
		kind := "function call"
		if strings.HasPrefix(it.Type, "custom_tool_call") {
			kind = "custom tool call"
		}
		answered := kind + " output"
		if strings.HasPrefix(it.Type, "tool_search_") {
			kind, answered = "tool search call", "tool search output"
		}
		switch {
		case it.IsToolCall() && !outputs[it.CallID]:
			return badRequest("No tool output found for " + kind + " " + it.CallID + ".")
		case it.IsToolOutput() && !calls[it.CallID]:
			return badRequest("No tool call found for " + answered + " with call_id " + it.CallID + ".")
		}
	}
	return nil
}

func badRequest(message string) error {
	return &codexapi.APIError{StatusCode: 400, Type: "invalid_request_error", Message: message}
}

// Items is a whole reply made of items: Created, one OutputItemDone per
// item, then Completed.
func Items(items ...codexapi.Item) Reply {
	id := nextID("resp")
	events := []codexapi.Event{codexapi.Created{ResponseID: id}}
	for _, it := range items {
		events = append(events, codexapi.OutputItemDone{Item: it})
	}
	return Reply{Events: append(events, codexapi.Completed{ResponseID: id})}
}

// Summarized is a reply that reasons first, with a summary of the
// reasoning in parts, which come as the API sends them: a reasoning item
// opened, then for each part ReasoningSummaryPartAdded, its text in
// pieces of a few characters, ReasoningSummaryTextDone with the whole of
// it; then the reasoning item whole, then the items. Lesson 24.
func Summarized(parts []string, items ...codexapi.Item) Reply {
	id := nextID("resp")
	rs := codexapi.Item{Type: "reasoning", ID: nextID("rs")}
	events := []codexapi.Event{codexapi.Created{ResponseID: id}, codexapi.OutputItemAdded{Item: rs}}
	for i, part := range parts {
		events = append(events, codexapi.ReasoningSummaryPartAdded{ItemID: rs.ID, SummaryIndex: i})
		for r := []rune(part); len(r) > 0; {
			n := min(len(r), 4)
			events = append(events, codexapi.ReasoningSummaryTextDelta{ItemID: rs.ID, SummaryIndex: i, Delta: string(r[:n])})
			r = r[n:]
		}
		events = append(events, codexapi.ReasoningSummaryTextDone{ItemID: rs.ID, SummaryIndex: i, Text: part})
		rs.Summary = append(rs.Summary, codexapi.ContentPart{Type: "summary_text", Text: part})
	}
	events = append(events, codexapi.OutputItemDone{Item: rs})
	for _, it := range items {
		events = append(events, codexapi.OutputItemDone{Item: it})
	}
	return Reply{Events: append(events, codexapi.Completed{ResponseID: id})}
}

// Written is a reply with one custom call, whose input comes as the API
// sends it, in pieces while the model writes them, here of size
// characters:
// OutputItemAdded, the CustomToolCallInputDeltas, then the call whole.
// Lesson 56.
func Written(call codexapi.Item, size int) Reply {
	id := nextID("resp")
	began := call
	began.Input, began.Status = "", "in_progress"
	events := []codexapi.Event{codexapi.Created{ResponseID: id}, codexapi.OutputItemAdded{Item: began}}
	for r := []rune(call.Input); len(r) > 0; {
		n := min(len(r), size)
		events = append(events, codexapi.CustomToolCallInputDelta{ItemID: call.ID, Delta: string(r[:n])})
		r = r[n:]
	}
	return Reply{Events: append(events, codexapi.OutputItemDone{Item: call}, codexapi.Completed{ResponseID: id})}
}

// Answer is a reply with nothing but the answer.
func Answer(text string) Reply { return Items(Message("final_answer", text)) }

// Calls is a reply in which the model only calls tools.
func Calls(calls ...codexapi.Item) Reply { return Items(calls...) }

// Fail is a reply that never comes: Stream returns err.
func Fail(err error) Reply { return Reply{Err: err} }

// Message is a message from the model. phase is "commentary",
// "partial_answer" or "final_answer".
func Message(phase, text string) codexapi.Item {
	return codexapi.Item{Type: "message", ID: nextID("msg"), Status: "completed", Role: "assistant",
		Phase: phase, Content: []codexapi.ContentPart{{Type: "output_text", Text: text,
			Annotations: json.RawMessage(`[]`), Logprobs: json.RawMessage(`[]`)}}}
}

// Call is a function_call item: the model asks for tool name with
// arguments (JSON in a string), labelled callID.
func Call(callID, name, arguments string) codexapi.Item {
	return codexapi.Item{Type: "function_call", ID: nextID("fc"), Status: "completed",
		CallID: callID, Name: name, Arguments: arguments}
}

// CustomCall is a custom_tool_call item: the model writes tool name input,
// labelled callID. Lesson 56.
func CustomCall(callID, name, input string) codexapi.Item {
	return codexapi.Item{Type: "custom_tool_call", ID: nextID("ctc"), Status: "completed",
		CallID: callID, Name: name, Input: input}
}

// ToolSearchCall is a tool_search_call item: the model looks for tools it
// was not given, with arguments, a JSON object, labelled callID. Lesson 65.
func ToolSearchCall(callID, arguments string) codexapi.Item {
	return codexapi.Item{Type: "tool_search_call", ID: nextID("tsc"), Status: "completed",
		CallID: callID, Execution: "client", Arguments: arguments}
}

// Recorded is a real reply recorded from the API, read from a JSON file
// and played back as events.
func Recorded(t testing.TB, path string) Reply {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r codexapi.Response
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return Reply{Events: r.Events()}
}

var lastID atomic.Int64

func nextID(prefix string) string {
	return fmt.Sprintf("%s_fake_%d", prefix, lastID.Add(1))
}

// clonePrompt copies a prompt down to the bytes, so that whatever the
// engine does to its slices later cannot change what the fake recorded.
func clonePrompt(p model.Prompt) model.Prompt {
	input := make([]codexapi.Item, len(p.Input))
	for i, it := range p.Input {
		it.Content = cloneParts(it.Content)
		it.Summary = cloneParts(it.Summary)
		it.Notes = nil // not sent, at either layer: the model does not see them (Lesson 87)
		input[i] = it
	}
	p.Input = input
	p.Tools = slices.Clone(p.Tools)
	if p.Reasoning != nil {
		r := *p.Reasoning
		p.Reasoning = &r
	}
	if p.Text != nil {
		tc := *p.Text
		p.Text = &tc
	}
	p.Meta, p.TurnState = nil, nil // the server's, not the model's (Metas, TurnStates)
	p.CacheKey = ""                // so is this (CacheKeys)
	return p
}

func cloneParts(parts []codexapi.ContentPart) []codexapi.ContentPart {
	parts = slices.Clone(parts)
	for i := range parts {
		parts[i].Annotations = bytes.Clone(parts[i].Annotations)
		parts[i].Logprobs = bytes.Clone(parts[i].Logprobs)
	}
	return parts
}
