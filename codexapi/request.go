// Package codexapi talks to the model over the Responses API
// (POST /v1/responses). It is kcodex's counterpart of Codex's codex-api
// crate: the engine decides what to send, this package sends it and reads
// the reply.
package codexapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/programming-pupil/kernel-codex/manual"
)

// ResponsesRequest is the JSON body of POST /responses. The fields keep the
// order of Codex's ResponsesApiRequest (codex-api/src/common.rs), which puts
// the routing fields first. Lesson 1 needs four of them, lesson 2 adds tools
// and reasoning, Lesson 24 the service tier and text, Lesson 25 what
// Responses Lite needs; later lessons add the rest.
type ResponsesRequest struct {
	// Model names the model that should answer.
	Model string `json:"model"`
	// Stream asks for the reply as a stream of events. Codex always sets
	// it; lesson 1 reads the reply in one piece, so it stays false here.
	Stream bool `json:"stream"`
	// ServiceTier asks for a way of serving the request: "priority" is
	// faster and costs more, "flex" slower and cheaper. "": the default.
	// Codex sends it right after stream, among the routing fields, and
	// only a tier the model's catalog entry lists, or flex (Lesson 24).
	ServiceTier string `json:"service_tier,omitempty"`
	// PreviousResponseID names the reply this request carries on from:
	// Input then holds only what came after it, and the server puts the
	// two together. Over HTTP kcodex sends store false and never sets it:
	// the server keeps no reply to carry on from. Over a WebSocket the
	// server keeps the last reply in the connection's memory (Lesson 32).
	// Codex puts it here, among the routing fields
	// (ResponseCreateWsRequest in codex-api/src/common.rs).
	PreviousResponseID string `json:"previous_response_id,omitempty"`
	// Input is the whole conversation, oldest first: a list of items.
	Input []Item `json:"input"`
	// Tools tells the model which functions the program can run for it.
	// The model never runs them: it asks with a "function_call" item, or
	// a "custom_tool_call" (Lesson 56).
	Tools []Tool `json:"tools,omitempty"`
	// ToolChoice says which tools the model may call in this reply. Nil
	// leaves it out, and the server takes "auto". Codex always sends
	// "auto", right here, after tools (Lesson 49).
	ToolChoice *ToolChoice `json:"tool_choice,omitempty"`
	// ParallelToolCalls says whether one reply may hold several calls.
	// Nil leaves it out, and the server takes true. Responses Lite needs
	// false, sent (Lesson 25). Codex sends true otherwise. It is not
	// whether kcodex runs the calls at once: that is each tool's to say
	// (Lesson 13). Lesson 49.
	ParallelToolCalls *bool `json:"parallel_tool_calls,omitempty"`
	// Reasoning sets how hard the model thinks before it answers or calls
	// a tool. Nil leaves it to the model's default.
	Reasoning *Reasoning `json:"reasoning,omitempty"`
	// Store false tells the server to keep nothing. The model remembers
	// nothing between requests anyway, so every request carries the whole
	// conversation. The server's default is true, so the field is always
	// sent (no omitempty), like Codex does.
	Store bool `json:"store"`
	// PromptCacheKey is what the server keeps the request under, in its
	// prompt cache: it finds there only what came under the same key, or,
	// left out, under none. Codex sends the session's id, to every
	// provider (Lesson 77).
	PromptCacheKey string `json:"prompt_cache_key,omitempty"`
	// PromptCacheOptions says how long the server is to keep it. Nil: 30
	// minutes from when it was last used, at least (Lesson 77).
	PromptCacheOptions *PromptCacheOptions `json:"prompt_cache_options,omitempty"`
	// Text says how the model writes its answer: Verbosity, how much of
	// it. Nil leaves it to the model. Codex also puts the JSON Schema of
	// --output-schema in it, as text.format. Lesson 24.
	Text *TextControls `json:"text,omitempty"`

	// ClientMetadata is who asks: the installation, the session, the
	// turn, as strings by key. The server keeps it with the request; the
	// model never sees it. Codex sends it with every request, to every
	// provider, last in the body. Lesson 30.
	ClientMetadata map[string]string `json:"client_metadata,omitempty"`
	// AccessPrograms, if not nil, says which access program this request
	// is to run under: which set of the server's safety rules (Lesson 37).
	// Nil leaves the field out, and the server picks; it is never sent as
	// null, which the API refuses. Codex leaves it out the same way
	// (skip_serializing_if, codex-api/src/common.rs).
	AccessPrograms *AccessPrograms `json:"access_programs,omitempty"`

	// ResponsesLite sends the request header ResponsesLiteHeader, which
	// is not part of the body. With it the server holds the request to
	// Responses Lite's terms: reasoning.context "all_turns" and
	// parallel_tool_calls false, or 400. Lesson 25.
	ResponsesLite bool `json:"-"`
	// Header is sent with this request only: which session, which turn
	// (Lesson 30). It wins over the provider's (Client.Header), as in
	// Codex, where the request's own headers go after the provider's.
	Header http.Header `json:"-"`
	// TurnState, if not nil, is the turn's sticky routing: its token, if
	// it has one, goes in TurnStateHeader; the token of a 200 OK reply is
	// kept in it, if it has none yet. Lesson 30.
	TurnState *TurnState `json:"-"`
	// Warmup asks for no reply: the server takes the request in, gets
	// what it needs ready, and answers with an id and nothing else, which
	// the next request can carry on from (PreviousResponseID). Over a
	// WebSocket only, where it goes as "generate": false; over HTTP it is
	// refused (ErrWarmupOverHTTP). Codex sends it at the start of a
	// session (prewarm_websocket). Lesson 33.
	Warmup bool `json:"-"`
}

// The access programs a request may ask for, under access_programs.cyber
// (Lesson 37): the standard safety rules, or one of Daybreak's, for
// cybersecurity work an account was approved for. The server decides
// whether the account may: asking is not having. Codex's
// CyberAccessProgram (protocol/src/turn_input.rs).
const (
	ProgramStandard     = "standard"
	ProgramDaybreakBlue = "daybreak_blue"
	ProgramDaybreakRed  = "daybreak_red"
)

// Programs are the access programs there are, in the order Codex lists
// them.
var Programs = []string{ProgramStandard, ProgramDaybreakBlue, ProgramDaybreakRed}

// AccessPrograms is the "access_programs" request field. Codex's
// AccessPrograms (codex-api/src/common.rs).
type AccessPrograms struct {
	// Cyber is the program for cybersecurity: one of Programs. The API
	// refuses null here too, and kcodex never sends it empty.
	Cyber string `json:"cyber"`
}

// PromptCacheOptions is the "prompt_cache_options" request field, as much
// of it as Codex sends (codex-api/src/common.rs). The API takes more there:
// breakpoints of one's own, a request that only fills the cache, another to
// be compared with.
type PromptCacheOptions struct {
	// TTL is "30m" or "12h": how long what this request adds to the cache
	// is kept, at least. Keeping it for 12 hours costs twice what 30
	// minutes do; reading it costs the same.
	TTL string `json:"ttl"`
}

// TextControls is the "text" request field. Codex's TextControls
// (codex-api/src/common.rs).
type TextControls struct {
	// Verbosity is "low", "medium" or "high": how long the answer is,
	// not how hard the model thinks.
	Verbosity string `json:"verbosity,omitempty"`
}

// Item is one entry of a request's input or a response's output. Type says
// which kind it is, and each kind uses its own fields:
//
//   - "message": Role and Content (Phase on the model's messages);
//   - "reasoning": the model's thinking, kept as EncryptedContent;
//   - "function_call": the model asks the program to run tool Name with
//     Arguments, and labels the request CallID;
//   - "function_call_output": the program's result, Output or
//     OutputParts, for CallID;
//   - "custom_tool_call": the model asks the program to run the custom tool
//     Name with Input, any text, labelled CallID (Lesson 56);
//   - "custom_tool_call_output": the program's result for it, as above;
//   - "configuration_update": a change of Reasoning effort from here on,
//     that leaves the request's own reasoning field, and the prefix, as
//     they were (Lesson 24);
//   - "additional_tools": tool descriptions (Tools) given in the input
//     instead of the request's tools field (Lesson 25);
//   - "web_search_call": a search the server ran by itself, or a page it
//     opened (Action); nothing answers it (Lesson 63);
//   - "tool_search_call": the model looks for tools it was not given, with
//     Arguments, labelled CallID (Lesson 65);
//   - "tool_search_output": the tools found (Tools), which the model may
//     call from here on;
//   - "compaction": what the server made of all that came before it, as
//     EncryptedContent (Lesson 102, IsSealed).
//
// Output items have the same shape as input items, so a reply's items go
// into the next request as they are.
type Item struct {
	Type    string        `json:"type"`
	ID      string        `json:"id,omitempty"`     // set by the server on output items
	Status  string        `json:"status,omitempty"` // "completed", "incomplete"…
	Role    string        `json:"role,omitempty"`   // "developer", "user" or "assistant"
	Content []ContentPart `json:"content,omitempty"`
	// Tools belongs to "additional_tools": the tools it gives the model,
	// a JSON array of namespaces (see Namespaces). Raw JSON, as Codex keeps
	// it, and so that an item still prints with %q. Lesson 25. And to
	// "tool_search_output", for the same (see LoadedTools). Lesson 65.
	Tools json.RawMessage `json:"tools,omitempty"`
	// Phase marks the model's messages: "commentary" for a note while it
	// is still working (say, before calling tools), "partial_answer" for
	// part of the answer, "final_answer" for the answer itself. The model
	// reads it too, so it goes back unchanged.
	Phase string `json:"phase,omitempty"`

	// Summary and EncryptedContent belong to "reasoning" items. With
	// store false the server keeps nothing, so the thinking comes back
	// encrypted and the program carries it into the next request. A
	// "compaction" has only EncryptedContent, all of a conversation in it.
	Summary          []ContentPart `json:"summary,omitempty"`
	EncryptedContent string        `json:"encrypted_content,omitempty"`

	// CallID pairs a "function_call" with its "function_call_output" (one
	// without a CallID is a ContextOutput),
	// a "custom_tool_call" with its "custom_tool_call_output", and a
	// "tool_search_call" with its "tool_search_output".
	CallID string `json:"call_id,omitempty"`
	// Execution belongs to "tool_search_call" and "tool_search_output":
	// who searches, "client", the program, or "server". Lesson 65.
	Execution string `json:"execution,omitempty"`
	// Name and Arguments belong to "function_call". Arguments is a string
	// that holds JSON, not a JSON object: the program parses it. A
	// "tool_search_call" has Arguments and no Name, and there it is the
	// object itself on the wire: here, its JSON (Lesson 65).
	Name string `json:"name,omitempty"`
	// Namespace is the namespace of the tool called, when it is in one
	// (NamespaceTool): "tickets" for tickets' search. It goes back into
	// the history as it came: the server takes the call without it, but
	// then nothing says which search it was. Calls to plain tools have
	// none, and the "functions" of Responses Lite is not sent back either.
	// Lesson 47.
	Namespace string `json:"namespace,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// Input belongs to "custom_tool_call": what the model wrote for the
	// tool, as it wrote it. It is not JSON in a string, as Arguments is:
	// a newline in it is a newline. Lesson 56.
	Input string `json:"input,omitempty"`
	// Output belongs to "function_call_output" and
	// "custom_tool_call_output": the tool's result as text.
	Output string `json:"output,omitempty"`
	// OutputParts is the result instead of Output, when text is not all
	// of it: an image, say. They are one field in JSON, "output", a string
	// or an array; never both here. Result is the one that is set.
	// Lesson 59.
	OutputParts []ContentPart `json:"-"`
	// Reasoning belongs to "configuration_update": the effort the model
	// is to use from this item on. A value, not a pointer, so that an
	// item still prints with %q; omitzero leaves it out of other items.
	// Lesson 24.
	Reasoning ConfigurationReasoning `json:"reasoning,omitzero"`
	// Action belongs to "web_search_call": what the server did, a JSON
	// object (WebSearchAction reads it). Raw, and it goes back as it came:
	// it is all the history has of a search. Without it the server takes
	// the item all the same, and the model does not know it has searched.
	// Lesson 63.
	Action json.RawMessage `json:"action,omitempty"`

	// Notes say of each part of Content what it is and who wrote it: one for
	// each, in the same order. nil: nobody noted anything, as for what the
	// model wrote. They are not sent, and not read from what a server sends;
	// they are in the session's file (Filed). Lesson 87.
	Notes []Note `json:"-"`

	// Cut is that of the Result it was made of. It is told of as the item goes
	// into the history (engine.OutputCut), and gone from it then: neither
	// sent nor written down. Lesson 91.
	Cut Cut `json:"-"`
}

// ConfigurationReasoning is what a configuration_update changes: the
// effort. Codex's ConfigurationReasoning (protocol/src/models.rs).
type ConfigurationReasoning struct {
	Effort string `json:"effort"`
}

// ConfigurationUpdate is an item that changes the reasoning effort for
// what comes after it in the input. The request's reasoning.effort stays
// what it was: changing it would rewrite the instructions the server puts
// before the input, and the cached prefix would be lost. OpenAI's prompt
// caching guide says so, for "supported GPT-6 and later models". Codex
// appends one after the user's input when the effort changes
// (core/src/session/reasoning_effort.rs). Lesson 24.
func ConfigurationUpdate(effort string) Item {
	return Item{Type: "configuration_update", Reasoning: ConfigurationReasoning{Effort: effort}}
}

// MarshalJSON writes the fields the API requires for each kind of item,
// even when they are empty. omitempty alone would drop them: a reasoning
// item without "summary" is rejected with 400 missing_required_parameter,
// even if the summary is just [].
func (it Item) MarshalJSON() ([]byte, error) {
	type plain Item // same fields, no MarshalJSON: no recursion
	switch it.Type {
	case "reasoning":
		return marshal(struct {
			plain
			Summary []ContentPart `json:"summary"` // required, may be []
		}{plain(it), orEmpty(it.Summary)})
	case "function_call":
		return marshal(struct {
			plain
			Arguments string `json:"arguments"` // required, may be ""
		}{plain(it), it.Arguments})
	case "custom_tool_call": // Lesson 56
		return marshal(struct {
			plain
			Input string `json:"input"` // required, may be ""
		}{plain(it), it.Input})
	case "tool_search_call": // Lesson 65
		return it.marshalToolSearchCall()
	case "tool_search_output": // Tools is required, may be []
		if it.Tools == nil {
			it.Tools = json.RawMessage("[]")
		}
	case "function_call_output", "custom_tool_call_output":
		var output any = it.Output // required, may be ""
		if it.OutputParts != nil { // Lesson 59
			output = it.OutputParts
		}
		return marshal(struct {
			plain
			Output any `json:"output"`
		}{plain(it), output})
	}
	return marshal(plain(it))
}

// marshal is json.Marshal, but for <, > and &, which it leaves as they are.
// Whoever writes the whole decides: a request's body has them as \u003c, a
// session's file and what a person reads as <. Were they escaped here, no
// one could undo it. Lesson 76.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// UnmarshalJSON reads an item back, from a session's file above all: its
// output is a string, as every one was up to lesson 58, or an array
// (Lesson 59); its arguments are a string, or, those of a tool_search_call,
// an object (Lesson 65).
func (it *Item) UnmarshalJSON(b []byte) error {
	type plain Item
	v := struct {
		*plain
		Output    json.RawMessage `json:"output"`
		Arguments json.RawMessage `json:"arguments"`
	}{plain: (*plain)(it)}
	it.Output, it.OutputParts, it.Arguments = "", nil, ""
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if it.Type == "compaction_summary" { // the same thing, by an earlier name; Codex reads both
		it.Type = "compaction"
	}
	switch {
	case len(v.Arguments) == 0:
	case it.Type == "tool_search_call":
		it.Arguments = string(v.Arguments)
	default:
		if err := json.Unmarshal(v.Arguments, &it.Arguments); err != nil {
			return err
		}
	}
	switch {
	case len(v.Output) == 0:
		return nil
	case v.Output[0] == '[':
		return json.Unmarshal(v.Output, &it.OutputParts)
	}
	return json.Unmarshal(v.Output, &it.Output)
}

func orEmpty(parts []ContentPart) []ContentPart {
	if parts == nil {
		return []ContentPart{}
	}
	return parts
}

// ContentPart is one piece of a message. Text written by the program or the
// user is "input_text"; text written by the model is "output_text"; a
// reasoning item's summary is made of "summary_text" parts. A tool's result
// may be made of parts too, "input_text" and "input_image" (Lesson 59).
type ContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
	// ImageURL belongs to "input_image": the picture itself, as a data
	// URL (images.DataURL). The API reads one from the network as well;
	// kcodex sends none so. Its detail is left out, which stands for
	// "auto": kcodex makes the picture the size the model takes before it
	// sends it (images.Budget), and leaves the server nothing to choose.
	ImageURL string `json:"image_url,omitempty"`
	// Annotations and Logprobs come with the model's "output_text" parts,
	// usually as []. Kept as raw JSON, empty arrays included, so the part
	// goes back exactly as it came. Codex keeps them too (ContentItem in
	// protocol/src/models.rs).
	Annotations json.RawMessage `json:"annotations,omitempty"`
	Logprobs    json.RawMessage `json:"logprobs,omitempty"`
}

// MarshalJSON writes a part as it always was, and an image without a
// "text": it has none, not an empty one.
func (p ContentPart) MarshalJSON() ([]byte, error) {
	if p.Type == "input_image" {
		return marshal(struct {
			Type     string `json:"type"`
			ImageURL string `json:"image_url"`
		}{p.Type, p.ImageURL})
	}
	type plain ContentPart
	return marshal(plain(p))
}

// DeveloperMessage is an instruction from the program: the rules the model
// should follow. Codex sends its base instructions this way, as the first
// item of the input.
func DeveloperMessage(text string) Item { return inputMessage("developer", text) }

// UserMessage is what the user typed.
func UserMessage(text string) Item { return inputMessage("user", text) }

func inputMessage(role, text string) Item {
	return Item{Type: "message", Role: role, Content: []ContentPart{{Type: "input_text", Text: text}}}
}

// QualifiedName is a call's tool as kcodex names it to people and in its
// own lookups: "tickets.search" for a tool in a namespace, the bare name
// otherwise. A dot cannot be in a name the server takes, so the two parts
// can always be told apart. The "functions" namespace is no namespace.
// Lesson 47.
func (it Item) QualifiedName() string {
	if it.Type == "tool_search_call" { // Lesson 65: it says in its type what it calls
		return ToolSearchTool
	}
	return QualifiedName(it.Namespace, it.Name)
}

// QualifiedName is namespace.name, or name alone when namespace is "" or
// "functions".
func QualifiedName(namespace, name string) string {
	if namespace == "" || namespace == FunctionsNamespace {
		return name
	}
	return namespace + "." + name
}

// FunctionCallOutput is the program's answer to the function_call labelled
// callID. Every call needs exactly one, or the next request is rejected.
func FunctionCallOutput(callID, output string) Item {
	return Item{Type: "function_call_output", CallID: callID, Output: output}
}

// ContextNamespace is the namespace of a ContextOutput: Codex's (SPEC_NAMESPACE,
// context-fragments/src/additional_context.rs).
const ContextNamespace = "agent"

// ContextOutput is something the program brings by itself, as the output of a
// tool, name, which nobody called: the API takes a "function_call_output"
// without a call_id. The model reads it as what it is, a thing that was found
// somewhere, and in nobody's voice: a message has to be somebody's. Lesson 82.
func ContextOutput(name, text string) Item {
	return Item{Type: "function_call_output", Namespace: ContextNamespace, Name: name, Output: text}
}

// IsContextOutput says whether it is a ContextOutput.
func (it Item) IsContextOutput() bool {
	return it.Type == "function_call_output" && it.CallID == ""
}

// Lesson 56: a call may be of a function, its arguments JSON, or of a
// custom tool, its input any text; since lesson 65 also of tool_search.
// Only what makes a call, reads its input or answers it needs to know
// which; whatever pairs calls with their results asks IsToolCall and
// IsToolOutput.

// IsToolCall says whether it is a call the program must answer: a
// function_call, a custom_tool_call, or a tool_search_call the server did
// not run itself.
func (it Item) IsToolCall() bool {
	return it.Type == "function_call" || it.Type == "custom_tool_call" ||
		it.Type == "tool_search_call" && !it.serverSearch()
}

// IsToolOutput says whether it answers a call. A "function_call_output" with
// no call_id answers none (IsContextOutput).
func (it Item) IsToolOutput() bool {
	return it.Type == "function_call_output" && it.CallID != "" || it.Type == "custom_tool_call_output" ||
		it.Type == "tool_search_output" && !it.serverSearch()
}

// FromModel says whether the model wrote it: something it said or thought, or a call.
func (it Item) FromModel() bool {
	return it.Role == "assistant" || it.Type == "reasoning" || it.IsToolCall()
}

// CallInput is what the call was made with, as the model wrote it: a
// function's Arguments, a custom tool's Input.
func (it Item) CallInput() string {
	if it.Type == "custom_tool_call" {
		return it.Input
	}
	return it.Arguments
}

// ToolOutput is the program's answer to call, of the call's own kind.
// Codex keeps the kinds apart too: its history pairs a custom_tool_call
// with a custom_tool_call_output only (core/src/context_manager/
// normalize.rs), though the API was seen to take a function_call_output
// for one.
func ToolOutput(call Item, output string) Item {
	return ToolResult(call, Result{Text: output})
}

// Tool describes one function the model may call: its name, what it does,
// and the JSON Schema of its arguments. Codex's version is ResponsesApiTool
// (tools/src/responses_api.rs); the fields are in the same order.
//
// Since lesson 47 a Tool may also be a namespace: Type "namespace", a
// Name and Description of its own, and the functions in it in Tools
// (NamespaceTool). Since lesson 56 it may be a custom tool: Type
// "custom", with a Format in place of Parameters (CustomTool). Since
// lesson 63 it may be one the server runs: Type "web_search", with a
// WebSearch and nothing else (HostedWebSearch). Since lesson 65 it may be
// the one to look for others with: Type "tool_search", with a Description
// and Parameters (ToolSearch). Codex's ToolSpec has these kinds.
type Tool struct {
	Type        string `json:"type"` // "function", "namespace", "custom", "web_search" or "tool_search"
	Name        string `json:"name"`
	Description string `json:"description"`
	// Strict makes the model's arguments follow Parameters exactly. It
	// needs every property listed in "required" and
	// "additionalProperties": false. Lesson 47 checks the rest of what it
	// needs (tools/jsonschema).
	Strict bool `json:"strict"`
	// DeferLoading says the function is one the model has to look for
	// (tool_search). On the wire it is true on the functions a search
	// found, in a tool_search_output, and nowhere else. In a program's own
	// lists (tools.Deferred, Registry.Specs) it says the function may be
	// left out of the requests until then; whether it is, the session
	// decides. Never on a namespace: each function in it says. Lesson 65.
	DeferLoading bool `json:"defer_loading,omitempty"`
	// DirectOnly says the function is one the model calls itself, and no
	// script calls for it (tools.DirectOnly). It is not sent. Never on a
	// namespace: each function in it says. Lesson 71.
	DirectOnly bool            `json:"-"`
	Parameters json.RawMessage `json:"parameters"`
	// Manual is Description in pieces, when it is exec's and tells of all the
	// other tools (tools.OnlyScripts): what one of them says can then be told
	// alone. It is not sent. Lesson 86.
	Manual *manual.Manual `json:"-"`
	// FullParameters is the whole schema of the arguments, when
	// Parameters is a copy of it cut down to fit (Lesson 48): a call's
	// arguments are checked against it. It is not sent.
	FullParameters json.RawMessage `json:"-"`
	// Tools are a namespace's functions. Lesson 47.
	Tools []Tool `json:"tools,omitempty"`
	// OutputSchema says what the function returns, as JSON, for a program
	// that reads its output as data; the model reads the output as text
	// and never sees this: it is not sent. Codex keeps it out of the
	// request too, and its code mode writes the return types of the tools
	// from it. Lesson 47.
	OutputSchema json.RawMessage `json:"-"`
	// Format says what text a custom tool takes; nil: any. Lesson 56.
	Format *ToolFormat `json:"format,omitempty"`
	// Freeform, on a function, is the same tool as a custom one, for the
	// models that take it so: a request has one of the two. It is not
	// sent as part of the function. Lesson 56.
	Freeform *Tool `json:"-"`
	// WebSearch belongs to "web_search": how the server is to search.
	// Its fields go beside type. Lesson 63.
	WebSearch *WebSearch `json:"-"`
}

// ToolFormat is the "format" of a custom tool: a grammar its input keeps
// to. The server holds the model to it as it writes, one token at a time,
// so an input that does not fit is never written; what the grammar cannot
// say, whether a patch fits the file say, it cannot hold it to. Codex's
// FreeformToolFormat (tools/src/responses_api.rs). Lesson 56.
type ToolFormat struct {
	Type       string `json:"type"`       // "grammar"
	Syntax     string `json:"syntax"`     // "lark" or "regex"
	Definition string `json:"definition"` // the grammar
}

// MarshalJSON writes a function as it always was, and a namespace with
// only the fields a namespace has: type, name, description (even "", as
// Codex sends it) and tools; a custom tool with type, name, description
// and format; one the server runs with type and its settings; tool_search
// with who searches, its description and its parameters.
func (t Tool) MarshalJSON() ([]byte, error) {
	if t.Hosted() { // Lesson 63
		return t.marshalHosted()
	}
	if t.Type == "custom" {
		return marshal(struct {
			Type         string      `json:"type"`
			Name         string      `json:"name"`
			Description  string      `json:"description"`
			DeferLoading bool        `json:"defer_loading,omitempty"` // Lesson 65
			Format       *ToolFormat `json:"format,omitempty"`
		}{t.Type, t.Name, t.Description, t.DeferLoading, t.Format})
	}
	if t.Type == ToolSearchTool { // Lesson 65
		return t.marshalToolSearch()
	}
	if t.Type == "namespace" {
		return marshal(struct {
			Type        string `json:"type"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Tools       []Tool `json:"tools"`
		}{t.Type, t.Name, t.Description, t.Tools})
	}
	type function Tool // the same fields, without this method
	f := function(t)
	f.Tools = nil
	return marshal(f)
}

// FunctionTool returns a strict function tool.
func FunctionTool(name, description string, parameters json.RawMessage) Tool {
	return Tool{Type: "function", Name: name, Description: description, Strict: true, Parameters: parameters}
}

// CustomTool returns a custom tool, which Codex calls freeform: the model
// writes it any text, not JSON, that keeps to format, if there is one.
// Good for what is text already and would need escaping in a JSON string:
// a patch, a program. Not every server and model knows them. Lesson 56.
func CustomTool(name, description string, format *ToolFormat) Tool {
	return Tool{Type: "custom", Name: name, Description: description, Format: format}
}

// NamespaceTool returns a namespace named name holding fns: tools of one
// source under one name, as the function calling guide puts it ("crm",
// "billing"), so that tickets' search and crm's search are not the same
// "search". The model's call says which (Item.Namespace). Lesson 47.
func NamespaceTool(name, description string, fns ...Tool) Tool {
	return Tool{Type: "namespace", Name: name, Description: description, Tools: fns}
}

// QualifiedNames are the names of the functions t gives the model, as
// Item.QualifiedName writes a call to them: one for a function, one for
// each function in a namespace.
func (t Tool) QualifiedNames() []string {
	if t.Type != "namespace" {
		return []string{t.Name}
	}
	var names []string
	for _, f := range t.Tools {
		names = append(names, QualifiedName(t.Name, f.Name))
	}
	return names
}

// FunctionsNamespace is the namespace that holds the plain functions in an
// additional_tools item. Its calls come back named as plain functions
// are, without the namespace.
const FunctionsNamespace = "functions"

// Namespace is a group of tools under one name, as an additional_tools
// item gives them. Codex's ResponsesApiNamespace
// (tools/src/responses_api.rs).
type Namespace struct {
	Type        string `json:"type"` // "namespace"
	Name        string `json:"name"`
	Description string `json:"description"` // sent even when "", as Codex does
	Tools       []Tool `json:"tools"`

	// toolSearch, if not nil, is what is there instead: tool_search, which
	// goes beside the namespaces and not in one. Lesson 65.
	toolSearch *Tool
}

// MarshalJSON writes tool_search as the tool it is.
func (n Namespace) MarshalJSON() ([]byte, error) {
	if n.toolSearch != nil {
		return marshal(*n.toolSearch)
	}
	type plain Namespace
	return marshal(plain(n))
}

// AdditionalTools is an item that gives the model tools from inside the
// input: a developer item, its functions in the namespace "functions".
// Responses Lite puts its tools there, at the head of the input, and
// leaves the request's tools field out. Codex builds it the same way
// (create_tools_json_for_responses_lite in tools/src/tool_spec.rs).
// Lesson 25.
//
// A namespace among tools stays a namespace of its own, where it was;
// "functions" goes where the first plain function was, as Codex puts it.
// Lesson 47. So does tool_search stay as it is, beside them: inside
// "functions" it would be one of them. Lesson 65.
func AdditionalTools(tools []Tool) (Item, error) {
	ns := []Namespace{} // [], not null, when there is none: Lesson 85
	at := -1            // where "functions" goes
	var plain []Tool
	for _, t := range tools {
		if t.Type == "namespace" {
			ns = append(ns, Namespace{Type: "namespace", Name: t.Name, Description: t.Description, Tools: t.Tools})
			continue
		}
		if t.Type == ToolSearchTool {
			ns = append(ns, Namespace{Type: t.Type, Name: t.Name, Description: t.Description, toolSearch: &t})
			continue
		}
		if at < 0 {
			at = len(ns)
		}
		plain = append(plain, t)
	}
	if at >= 0 {
		ns = slices.Insert(ns, at, Namespace{Type: "namespace", Name: FunctionsNamespace, Tools: plain})
	}
	raw, err := marshal(ns)
	if err != nil {
		return Item{}, err
	}
	return Item{Type: "additional_tools", Role: "developer", Tools: raw}, nil
}

// Namespaces reads the tools of an additional_tools item. Lesson 25. Its
// tool_search, if it has one, is among them, by its Type (Lesson 65).
func (it Item) Namespaces() ([]Namespace, error) {
	var ns []Namespace
	err := json.Unmarshal(it.Tools, &ns)
	for i := range ns {
		if ns[i].Type == ToolSearchTool {
			ns[i].Name = ns[i].Type
		}
	}
	return ns, err
}

// Reasoning is the "reasoning" request field. A reply carries it back,
// saying what the model actually used.
type Reasoning struct {
	// Effort is "low", "medium", "high"… "": left out, as Codex leaves it
	// out when it has none; the model uses its own default.
	Effort string `json:"effort,omitempty"`
	// Summary asks for a summary of the reasoning: "auto", "concise" or
	// "detailed". "": none, and the reply's reasoning items have an empty
	// summary. Lesson 24.
	Summary string `json:"summary,omitempty"`
	// Context says which reasoning items of the history the model may use:
	// "current_turn", only this turn's (those after the last user message);
	// "all_turns", earlier turns' too. Empty leaves it to the model, and
	// the reply says what that was: all_turns for gpt-6-luna. Codex sends
	// all_turns to Responses Lite models only and leaves it empty for the
	// rest (build_reasoning in core/src/client.rs).
	Context string `json:"context,omitempty"`
}
