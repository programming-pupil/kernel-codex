// Package apitest is a fake Responses API: a server on a local port that
// plays back the same scripts as modeltest. modeltest stands in for the
// whole model behind the model.Model interface, so a test written with it
// never runs the HTTP client, the SSE reader or the idle timeout. This
// server stands in for the API alone: everything from the HTTP client up
// is the real kcodex. One script, two layers: a test moves from one to
// the other by swapping modeltest.New for apitest.New.
//
// Like modeltest, and like the real API, it refuses a request whose calls
// and results do not pair up, with the same 400. A Responses Lite request
// it holds to Lite's terms, as the real API does (Lesson 25). It can
// speak Chat Completions instead, the same scripts in chunks (Chat,
// Lesson 31).
//
// Codex fakes the model only at this layer: its core tests mount replies
// on a wiremock server (core/tests/common/responses.rs), and every request
// goes through validate_request_fieldsinvariants.
package apitest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// NoNetwork names the environment variable that says the tests run where
// no port may be opened: a sandbox with the network cut off. New skips
// the test then, instead of failing it. Codex's tests skip the same way
// (skip_if_no_network!, which reads CODEX_SANDBOX_NETWORK_DISABLED, set
// by Codex's own sandbox on the commands it runs).
const NoNetwork = "KCODEX_SANDBOX_NETWORK_DISABLED"

// Server is the fake. Make one with New or NewFunc.
type Server struct {
	t      testing.TB
	srv    *httptest.Server
	script []modeltest.Reply                           // New
	choose func(n int, p model.Prompt) modeltest.Reply // NewFunc

	mu       sync.Mutex
	path     string                  // the API's: /v1/responses, unless At says
	chat     bool                    // speaks Chat Completions (Lesson 31)
	sent     []string                // the reasoning sent so far, Chat's way
	wantBack bool                    // WantReasoningBack
	valid    func(token string) bool // Accept's; nil: any token, or none
	prompts  []model.Prompt
	requests []Request
	used     int

	ws websockets // Lesson 32

	limits func() http.Header // SayLimits'; nil: not a word

	models     func(n int) ModelsReply // ServeModels; nil: /models is a 404
	modelsAt   string                  // where the catalog is, if not next to the API
	modelsSeen int                     // GETs of the catalog so far

	search   func(n int, req codexapi.SearchRequest) SearchReply // ServeSearch; nil: /alpha/search is a 404
	searches []codexapi.SearchRequest

	draw  func(n int, req codexapi.ImageRequest) ImageReply // ServeImages; nil: /images/… is a 404
	drawn []codexapi.ImageRequest

	ollama bool       // Ollama's
	heard  [][]string // Heard's
}

// Request is what a request carried besides its body: where it went, the
// query on its address, its headers. A provider's are there (Lesson 26).
type Request struct {
	Path   string
	Query  url.Values
	Header http.Header
	// ClientMetadata is the body's client_metadata: who asks, which
	// session, which turn. Not in Prompts: the model never sees it, as
	// it never sees the headers. Lesson 30.
	ClientMetadata map[string]string
	// Chat is the body of a request to Chat Completions, as it came; nil
	// for one to Responses. Lesson 31.
	Chat *codexapi.ChatRequest

	// Lesson 32. Websocket numbers the WebSocket a request came over,
	// from 1; 0 for a POST. Handshake marks the handshake's GET itself;
	// a response.create that came over the connection has its Path,
	// Query and Header. PreviousResponseID is the reply a request
	// carried on from, and Input what it carried: only what is new, when
	// it carried on. Prompts has the whole input, put back together.
	Websocket          int
	Handshake          bool
	PreviousResponseID string
	Input              []codexapi.Item
	// Warmup marks a response.create with "generate": false (Lesson 33):
	// the server answers it itself, with an id and no output, and it
	// takes no reply of the script; it is not among Prompts either.
	Warmup bool
	// AccessProgram is the body's access_programs.cyber, "" if it had
	// none: a warmup's too, which is not among Prompts. Lesson 37.
	AccessProgram string
	// Body is the request as it came: every byte the server's cache goes
	// by, and the key it goes under, which Prompts leave out. nil for what
	// is no request to a model. Lesson 77.
	Body []byte
}

// New starts a server that answers requests with the replies, in order,
// and stops it when the test ends. A request with no reply left gets a
// 500 and fails the test; so does a reply never asked for. A request the
// API would refuse uses no reply.
func New(t testing.TB, replies ...modeltest.Reply) *Server {
	t.Helper()
	s := start(t, &Server{t: t, script: replies})
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if left := len(s.script) - s.used; left > 0 {
			t.Errorf("apitest: %d of %d scripted replies were never asked for", left, len(s.script))
		}
	})
	return s
}

// NewFunc starts a server that works out each reply from the request; n
// is 1 for the first request, 2 for the second, and so on.
func NewFunc(t testing.TB, reply func(n int, p model.Prompt) modeltest.Reply) *Server {
	t.Helper()
	return start(t, &Server{t: t, choose: reply})
}

func start(t testing.TB, s *Server) *Server {
	t.Helper()
	if os.Getenv(NoNetwork) != "" {
		t.Skipf("apitest: %s is set: no local port to listen on", NoNetwork)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("apitest: %v (where no port may be opened, set %s=1 to skip)", err, NoNetwork)
	}
	s.path = "/v1/responses"
	s.srv = &httptest.Server{Listener: l, Config: &http.Server{Handler: s}}
	s.srv.Start()
	t.Cleanup(s.srv.Close)
	return s
}

// URL is the base URL to give the client in place of the OpenAI API's,
// up to and including /v1, as openai_base_url takes it.
func (s *Server) URL() string { return s.srv.URL + "/v1" }

// At serves the API at prefix in place of /v1: POST prefix/responses. It
// returns the base URL to give the client: Azure's, say, ends in /openai.
// Call it before the first request. Lesson 26.
func (s *Server) At(prefix string) string {
	prefix = "/" + strings.Trim(prefix, "/")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path = prefix + s.endpoint()
	return s.srv.URL + prefix
}

// endpoint is the path the API is at, after the base URL.
func (s *Server) endpoint() string {
	if s.chat {
		return "/chat/completions"
	}
	return "/responses"
}

// Accept makes the server check the bearer token of each request: one
// valid says no to gets the API's 401 for a wrong key, and uses no reply.
// The 401 is the API's, word for word: code invalid_api_key, a message
// that names the token. A token that runs out, a command that fetches a
// new one: Lesson 27.
func (s *Server) Accept(valid func(token string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.valid = valid
}

// Requests returns every request received so far, oldest first: the ones
// at an address the API is not at too, which got a 404. Lesson 26.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Prompts returns every request received so far, refused ones included,
// oldest first, as the prompts that made them. They read like
// modeltest's Prompts, so a test checks them the same way at either
// layer.
func (s *Server) Prompts() []model.Prompt {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.prompts)
}

// ServeHTTP answers POST /v1/responses (or where At says), and a
// WebSocket's handshake at the same address (Lesson 32); anything else is
// a 404.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, Request{Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone()})
	at := len(s.requests) - 1
	path, valid, chat := s.path, s.valid, s.chat
	models, modelsAt, search, draw := s.models, s.modelsAt, s.search, s.draw
	s.mu.Unlock()
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		maps.Copy(w.Header(), s.limitsNow()) // Lesson 90
	}
	if modelsAt == "" {
		modelsAt = strings.TrimSuffix(path, s.endpoint()) + "/models"
	}
	if models != nil && r.Method == http.MethodGet && r.URL.Path == modelsAt {
		s.serveModels(w, r, models, valid) // Lesson 34
		return
	}
	if search != nil && r.Method == http.MethodPost && r.URL.Path == strings.TrimSuffix(path, s.endpoint())+"/alpha/search" {
		s.serveSearch(w, r, search, valid) // Lesson 64
		return
	}
	if at, ok := strings.CutPrefix(r.URL.Path, strings.TrimSuffix(path, s.endpoint())+"/images/"); ok && draw != nil &&
		r.Method == http.MethodPost && (at == "generations" || at == "edits") {
		s.serveImages(w, r, draw, valid) // Lesson 69
		return
	}
	upgrade := r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && !chat
	if (r.Method != http.MethodPost && !upgrade) || r.URL.Path != path {
		http.NotFound(w, r)
		return
	}
	if token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); valid != nil && !valid(token) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="OpenAI API"`)
		writeError(w, &codexapi.APIError{StatusCode: http.StatusUnauthorized, Type: "invalid_request_error",
			Code: "invalid_api_key", Message: "Incorrect API key provided: " + token +
				". You can find your API key at https://platform.openai.com/account/api-keys."})
		return
	}
	if upgrade {
		s.serveWebsocket(w, r, at) // Lesson 32
		return
	}
	if chat {
		s.serveChat(w, r, at) // Lesson 31
		return
	}
	var req codexapi.ResponsesRequest
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusBadRequest,
			Type: "invalid_request_error", Message: "apitest: " + err.Error()})
		return
	}
	lite := r.Header.Get(codexapi.ResponsesLiteHeader) == "true"
	p := prompt(req, lite)
	s.mu.Lock()
	s.requests[at].Body = body // Lesson 77
	s.requests[at].ClientMetadata = req.ClientMetadata
	s.requests[at].Input = req.Input
	s.requests[at].AccessProgram = p.AccessProgram
	s.prompts = append(s.prompts, p)
	n := len(s.prompts)
	s.mu.Unlock()

	if ae := accessProgramsError(body); ae != nil { // Lesson 37
		writeError(w, ae)
		return
	}
	s.mu.Lock()
	ollama := s.ollama // Lesson 108
	s.mu.Unlock()
	if ollama {
		if ae := s.ollamas(body); ae != nil {
			writeError(w, ae)
			return
		}
	} else if ae := openAIsTerms(req); ae != nil {
		writeError(w, ae)
		return
	}
	if ae := toolChoiceError(req); ae != nil { // Lesson 49
		writeError(w, ae)
		return
	}
	if lite {
		if ae := liteError(req); ae != nil {
			writeError(w, ae)
			return
		}
	}
	if err := modeltest.PairingError(req.Input); err != nil && !ollama {
		var ae *codexapi.APIError
		errors.As(err, &ae)
		writeError(w, ae)
		return
	}
	if err := modeltest.SealedError(req.Model, req.Input); err != nil && !ollama { // Lesson 102
		var ae *codexapi.APIError
		errors.As(err, &ae)
		writeError(w, ae)
		return
	}

	if se := modeltest.SearchError(req.Input, req.Tools); se != nil && !ollama { // Lesson 63: 200 OK, then the error
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(encodeStreamError(se))
		return
	}

	reply, ok := s.next(n, p)
	if !ok {
		// Codex's gated server says the same when it runs out.
		http.Error(w, "no responses queued", http.StatusInternalServerError)
		return
	}
	if reply.Err != nil {
		var ae *codexapi.APIError
		if errors.As(reply.Err, &ae) {
			writeError(w, ae)
			return
		}
		hangUp() // any other error: the connection drops before a reply
	}

	for k, vs := range reply.Header { // Lesson 30
		w.Header()[k] = vs
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flush := func() {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	flush()
	for i, ev := range reply.Events {
		if !pass(r.Context(), reply, i) {
			return
		}
		if ollama {
			ev = ollamaSays(ev)
		}
		if _, err := w.Write(Encode(ev)); err != nil {
			return
		}
		flush()
	}
	if pass(r.Context(), reply, len(reply.Events)) {
		s.end(w, r, reply.End)
	}
}

// prompt is the Prompt that made req. A Responses Lite request has its
// tools in an additional_tools item of the input: they go back into Tools,
// the item out of the input, so that the prompt reads as the engine wrote
// it. Reasoning stays as it was sent, Lite's context all_turns included.
// Lesson 25.
//
// The item may be at the head, or in the history (Lesson 85). A second one
// says what has changed since: then all of them are left where they came, for
// where they are is what a test of those is about.
func prompt(req codexapi.ResponsesRequest, lite bool) model.Prompt {
	p := model.Prompt{Model: req.Model, Input: req.Input, Tools: req.Tools, Reasoning: req.Reasoning,
		ServiceTier: req.ServiceTier, Text: req.Text, ResponsesLite: lite,
		ToolChoice: req.ToolChoice} // Lesson 49
	if !lite { // Lite's false is the Model's, not the engine's
		p.ParallelToolCalls = req.ParallelToolCalls
	}
	if a := req.AccessPrograms; a != nil { // Lesson 37
		p.AccessProgram = a.Cyber
	}
	if o := req.PromptCacheOptions; o != nil { // Lesson 77
		p.CacheTTL = o.TTL
	}
	gives := func(it codexapi.Item) bool { return it.Type == "additional_tools" }
	at := slices.IndexFunc(p.Input, gives)
	if !lite || at < 0 || slices.ContainsFunc(p.Input[at+1:], gives) {
		return p
	}
	ns, err := p.Input[at].Namespaces()
	if err != nil || len(ns) > 1 || len(ns) == 1 && ns[0].Name != codexapi.FunctionsNamespace {
		return p // they are more than plain functions: left as it came
	}
	p.Tools, p.Input = req.Tools, slices.Delete(slices.Clone(p.Input), at, at+1)
	if len(ns) == 1 {
		p.Tools = append(ns[0].Tools, req.Tools...) // req.Tools: left where Lite takes none (Lesson 63)
	}
	return p
}

// accessProgramsError is the 400 the API gives a request whose body has
// access_programs, or its cyber, null, or a program it does not know; nil
// for one that keeps to its terms. The API's guide says so ("Both
// access_programs and cyber are optional. The API rejects null for either
// field"; "invalid values ... fail validation"), not in what words: these
// are apitest's own, and say so. Lesson 37.
func accessProgramsError(body []byte) *codexapi.APIError {
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return nil
	}
	raw, ok := fields["access_programs"]
	if !ok {
		return nil // not there: the server picks
	}
	refuse := func(why string) *codexapi.APIError {
		return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
			Param: "access_programs", Message: "apitest: " + why}
	}
	var a map[string]json.RawMessage
	switch {
	case string(raw) == "null":
		return refuse("access_programs may not be null")
	case json.Unmarshal(raw, &a) != nil:
		return refuse("access_programs is not an object")
	}
	cyber, ok := a["cyber"]
	if !ok {
		return nil // optional too
	}
	var program string
	switch {
	case string(cyber) == "null":
		return refuse("access_programs.cyber may not be null")
	case json.Unmarshal(cyber, &program) != nil || !slices.Contains(codexapi.Programs, program):
		return refuse("access_programs.cyber may not be " + string(cyber))
	}
	return nil
}

// liteError is the 400 the real API gives a request with the Responses
// Lite header that breaks Lite's terms, nil for one that keeps them. The
// words are the API's, and so is the order: with both wrong, the error
// is about reasoning.context.
// toolChoiceError is the 400 the API answers a tool_choice with that the
// request's tools cannot meet, in its words, as Lesson 49 saw them:
// "required" with no tools, a function not among the tools. A function in
// a namespace is not found by its name either.
func toolChoiceError(req codexapi.ResponsesRequest) *codexapi.APIError {
	c := req.ToolChoice
	if c == nil {
		return nil
	}
	var msg string
	switch {
	case c.Function != "":
		if !slices.ContainsFunc(req.Tools, func(t codexapi.Tool) bool { return t.Type == c.TypeOf(t.Name) && t.Name == c.Function }) {
			msg = fmt.Sprintf("Tool choice '%s' not found in 'tools' parameter.", c.Function)
		}
	case c.Mode == codexapi.ToolChoiceRequired && c.Allowed == nil && len(req.Tools) == 0:
		msg = "Tool choice 'required' must be specified with 'tools' parameter."
	}
	if msg == "" {
		return nil
	}
	return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
		Code: "validation_error", Param: "tool_choice", Message: msg}
}

func liteError(req codexapi.ResponsesRequest) *codexapi.APIError {
	refuse := func(param, want string) *codexapi.APIError {
		return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
			Code: "unsupported_value", Param: param, Message: "X-OpenAI-Internal-Codex-Responses-Lite requires `" +
				param + "` to be " + want + "."}
	}
	if req.Reasoning == nil || req.Reasoning.Context != "all_turns" {
		return refuse("reasoning.context", "`all_turns`")
	}
	if req.ParallelToolCalls == nil || *req.ParallelToolCalls { // left out, the API takes true
		return refuse("parallel_tool_calls", "false")
	}
	if slices.ContainsFunc(req.Tools, codexapi.Tool.Hosted) { // Lesson 63
		return &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
			Code: "unsupported_value", Param: "tools", Message: "X-OpenAI-Internal-Codex-Responses-Lite only supports " +
				"function tools, custom tools, and client-executed tool search."}
	}
	return nil
}

// next hands out the reply to request n.
func (s *Server) next(n int, p model.Prompt) (modeltest.Reply, bool) {
	if s.choose != nil {
		return s.choose(n, p), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used == len(s.script) {
		s.t.Errorf("apitest: request %d has no reply: the script has %d", n, len(s.script))
		return modeltest.Reply{}, false
	}
	s.used++
	return s.script[s.used-1], true
}

// pass holds the reply before event i if its gate is there, until the
// test opens the gate (true) or the client hangs up (false).
func pass(ctx context.Context, r modeltest.Reply, i int) bool {
	return r.Gate == nil || r.GateAt != i || r.Gate.Pass(ctx) == nil
}

// end finishes a reply after its events, the way modeltest's stream ends
// after them: nothing more (the stream closes; without Completed it was
// cut short), an error event, a server gone quiet, a connection dropped.
func (s *Server) end(w http.ResponseWriter, r *http.Request, end error) {
	var se *codexapi.StreamError
	switch {
	case end == nil:
	case errors.As(end, &se):
		_, _ = w.Write(encodeStreamError(se))
	case errors.Is(end, codexapi.ErrIdleTimeout):
		<-r.Context().Done() // say nothing until the client gives up
	default:
		hangUp()
	}
}

// hangUp drops the connection: no reply, or no end to the one begun.
func hangUp() { panic(http.ErrAbortHandler) }

// writeError answers with an error the way the API does: the status, a
// JSON body {"error": {...}}, and Retry-After if the error says when.
func writeError(w http.ResponseWriter, e *codexapi.APIError) {
	if !e.RetryAt.IsZero() {
		secs := math.Ceil(time.Until(e.RetryAt).Seconds())
		w.Header().Set("Retry-After", strconv.Itoa(max(0, int(secs))))
	}
	body, _ := json.Marshal(map[string]any{"error": map[string]any{
		"message": e.Message, "type": e.Type, "param": nullIfEmpty(e.Param), "code": nullIfEmpty(e.Code)}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.StatusCode)
	_, _ = w.Write(body)
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Encode writes one event as the API sends it over SSE: its type on an
// "event:" line, its JSON on a "data:" line, then a blank line. It writes
// only what kcodex reads; the API sends more fields, and more kinds of
// events, which kcodex passes over.
func Encode(ev codexapi.Event) []byte {
	return frame(eventData(ev))
}

// eventData is the JSON of one event, as the API sends it over SSE and
// over a WebSocket (Lesson 32).
func eventData(ev codexapi.Event) map[string]any {
	var data map[string]any
	switch ev := ev.(type) {
	case codexapi.Created:
		data = map[string]any{"type": "response.created",
			"response": codexapi.Response{ID: ev.ResponseID, Status: "in_progress"}}
	case codexapi.OutputItemAdded:
		data = map[string]any{"type": "response.output_item.added", "item": ev.Item}
	case codexapi.OutputItemDone:
		data = map[string]any{"type": "response.output_item.done", "item": ev.Item}
	case codexapi.OutputTextDelta:
		data = map[string]any{"type": "response.output_text.delta", "item_id": ev.ItemID, "delta": ev.Delta}
	case codexapi.FunctionCallArgumentsDelta:
		data = map[string]any{"type": "response.function_call_arguments.delta", "item_id": ev.ItemID, "delta": ev.Delta}
	case codexapi.CustomToolCallInputDelta: // Lesson 56
		data = map[string]any{"type": "response.custom_tool_call_input.delta", "item_id": ev.ItemID, "delta": ev.Delta}
	case codexapi.ReasoningSummaryPartAdded: // Lesson 24
		data = map[string]any{"type": "response.reasoning_summary_part.added", "item_id": ev.ItemID,
			"summary_index": ev.SummaryIndex, "part": map[string]any{"type": "summary_text", "text": ""}}
	case codexapi.ReasoningSummaryTextDelta:
		data = map[string]any{"type": "response.reasoning_summary_text.delta", "item_id": ev.ItemID,
			"summary_index": ev.SummaryIndex, "delta": ev.Delta}
	case codexapi.ReasoningSummaryTextDone:
		data = map[string]any{"type": "response.reasoning_summary_text.done", "item_id": ev.ItemID,
			"summary_index": ev.SummaryIndex, "text": ev.Text}
	case codexapi.ReasoningTextDelta:
		data = map[string]any{"type": "response.reasoning_text.delta", "item_id": ev.ItemID,
			"content_index": ev.ContentIndex, "delta": ev.Delta}
	case codexapi.ServerModel: // Lesson 36: as a WebSocket's metadata event carries it
		data = map[string]any{"type": "response.metadata", "headers": map[string]any{"openai-model": ev.Model}}
	case codexapi.SafetyBuffering: // Lesson 36
		md := map[string]any{"type": "safety_buffering", "use_cases": ev.UseCases, "reasons": ev.Reasons}
		if ev.FasterModel != "" {
			md["retry_model"] = ev.FasterModel
		}
		data = map[string]any{"type": "response.metadata", "metadata": md}
	case codexapi.VerificationRecommended: // Lesson 36
		data = map[string]any{"type": "response.metadata",
			"metadata": map[string]any{"openai_verification_recommendation": ev.Programs}}
	case codexapi.Completed:
		data = map[string]any{"type": "response.completed", "response": codexapi.Response{
			ID: ev.ResponseID, Status: "completed", Usage: ev.Usage, Reasoning: ev.Reasoning,
			InputTransformations: ev.InputTransformations, EndTurn: ev.EndTurn,
			ServiceTier: ev.ServiceTier, ToolUsage: searches(ev.Searches)}} // the last two: Lesson 89
	default:
		panic(fmt.Sprintf("apitest: cannot encode %T", ev))
	}
	return data
}

// encodeStreamError writes an error that comes inside the stream as the
// kind of event it came in: response.failed, response.incomplete or
// error. A time to try again goes in its headers, as Retry-After.
func encodeStreamError(e *codexapi.StreamError) []byte {
	return frame(streamErrorData(e))
}

// streamErrorData is the JSON of the event encodeStreamError writes.
func streamErrorData(e *codexapi.StreamError) map[string]any {
	body := map[string]any{"code": e.Code, "message": e.Message}
	if !e.RetryAt.IsZero() {
		body["headers"] = map[string]any{"retry-after": strconv.FormatFloat(time.Until(e.RetryAt).Seconds(), 'f', 3, 64)}
	}
	// What the reply was billed all the same (Lesson 89).
	billed := map[string]any{"usage": e.Usage, "service_tier": e.ServiceTier, "tool_usage": searches(e.Searches)}
	switch e.Event {
	case "response.failed":
		billed["status"], billed["error"] = "failed", body
		return map[string]any{"type": e.Event, "response": billed}
	case "response.incomplete":
		billed["status"], billed["incomplete_details"] = "incomplete", map[string]any{"reason": e.Code}
		return map[string]any{"type": e.Event, "response": billed}
	}
	body["type"] = "error"
	return body
}

// searches is the tool_usage of a reply the server ran n web searches for.
func searches(n int) (u codexapi.ToolUsage) {
	u.WebSearch.Requests = n
	return u
}

func frame(data map[string]any) []byte {
	b, err := json.Marshal(data)
	if err != nil {
		panic(err)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "event: %s\ndata: %s\n\n", data["type"], b)
	return []byte(out.String())
}
