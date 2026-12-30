package codexapi

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Lesson 31: a streamed Chat Completions reply is a run of chunks, each a
// JSON object on a "data:" line, and then "data: [DONE]". A chunk carries
// a delta of the model's one message: a few characters of its text, of
// its reasoning, of a tool call's arguments. Nothing says an item has
// begun or ended, as Responses' events do: the decoder works it out, and
// hands the engine the same events a Responses reply gives.
//
//	data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"reasoning_content":"先看"}}]}
//	data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"我来"}}]}
//	data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":""}}]}}]}
//	data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"path\""}}]}}]}
//	data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}
//	data: {"id":"chatcmpl-1","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":30}}
//	data: [DONE]
//
// Codex read the same chunks in codex-api/src/sse/chat.rs, until it was
// taken out.

// chatChunk is the JSON of one chunk.
type chatChunk struct {
	ID      string       `json:"id"`
	Choices []chatChoice `json:"choices"`
	// Usage comes in a chunk of its own, after the last choice and before
	// [DONE], when the request asked for it (include_usage).
	Usage *chatUsage `json:"usage"`
	// ServiceTier is as in Response. Lesson 89.
	ServiceTier string `json:"service_tier"`
	// Error: a server that fails after its 200 OK says so in a chunk.
	Error *errorBody `json:"error"`
}

type chatChoice struct {
	Index int        `json:"index"`
	Delta *chatDelta `json:"delta"`
	// Message is the whole message, in a reply that came whole.
	Message      *chatDelta `json:"message"`
	FinishReason string     `json:"finish_reason"`
}

// chatDelta is a piece of the model's message.
type chatDelta struct {
	Content string `json:"content"`
	// The reasoning, as text. OpenAI's Chat Completions sends none. The
	// servers that do have no one name for it: DeepSeek's is
	// reasoning_content; Codex, before it took Chat out, read reasoning.
	// Both are read.
	ReasoningContent string              `json:"reasoning_content"`
	Reasoning        string              `json:"reasoning"`
	ToolCalls        []chatToolCallDelta `json:"tool_calls"`
}

// chatToolCallDelta is a piece of one tool call. Index says which call:
// the first piece has its id, type and name; the arguments come in pieces
// after it.
type chatToolCallDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// chatUsage is Chat Completions' count of tokens. The names differ from
// Responses': prompt for input, completion for output.
type chatUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	TotalTokens         int `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	// PromptCacheHitTokens is DeepSeek's name for the cached part of the
	// input (its guide, Context Caching).
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
}

// usage is u as Responses counts it.
func (u *chatUsage) usage() *Usage {
	out := &Usage{InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens,
		TotalTokens: cmp.Or(u.TotalTokens, u.PromptTokens+u.CompletionTokens)}
	out.InputTokensDetails.CachedTokens = cmp.Or(u.PromptTokensDetails.CachedTokens, u.PromptCacheHitTokens)
	out.OutputTokensDetails.ReasoningTokens = u.CompletionTokensDetails.ReasoningTokens
	return out
}

// chatDecoder puts one reply together from its chunks.
type chatDecoder struct {
	id      string // the reply's, from its first chunk
	started bool   // Created handed out
	// The items, in the order they began: the reasoning, the message,
	// each call. A reply has one message at most, and one reasoning item.
	items     []*chatItem
	reasoning *chatItem
	message   *chatItem
	calls     map[int]*chatItem // by the index the server gives
	byID      map[string]int    // a call's index, by its id
	last      int               // the index of the call the last piece was of
	finished  bool              // a finish_reason came
	usage     *Usage
	tier      string // Lesson 89
	flushed   bool
	// cut is the error of a reply that ended and is not whole. It is handed
	// out once the usage is in, which comes in a chunk after it, or the
	// stream ends without one. Lesson 89.
	cut *StreamError
}

// chatItem is an item being put together, and its text so far.
type chatItem struct {
	item Item
	text strings.Builder
}

func (d *chatDecoder) next(data string) ([]Event, error) {
	data = strings.TrimSpace(data)
	if data == "[DONE]" {
		if d.cut != nil {
			return nil, d.cut
		}
		return d.flush()
	}
	var c chatChunk
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return nil, fmt.Errorf("decode chunk: %w", err)
	}
	return d.take(c, false)
}

func (d *chatDecoder) end() ([]Event, error) {
	if d.cut != nil {
		return nil, d.cut
	}
	if !d.finished {
		return nil, nil // no finish_reason: the reply was cut short
	}
	// A server that sends no [DONE] after the finish_reason: the reply
	// is whole all the same.
	events, err := d.flush()
	if err != nil {
		return nil, nil
	}
	return events, nil
}

func (d *chatDecoder) whole(data []byte) ([]Event, error) {
	var c chatChunk
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}
	events, err := d.take(c, true)
	if err != nil {
		return nil, err
	}
	if d.cut != nil { // it said no usage
		return nil, d.cut
	}
	rest, err := d.flush()
	return append(events, rest...), err
}

// take reads one chunk; whole says it is a whole reply, its message in
// Message, its calls without index.
func (d *chatDecoder) take(c chatChunk, whole bool) ([]Event, error) {
	if c.Error != nil {
		err := &StreamError{Event: "error", Code: c.Error.Code, Message: c.Error.Message}
		err.RetryAt = adviceIn(err.Code, err.Message, time.Now(), c.Error.Headers)
		return nil, err
	}
	var events []Event
	if !d.started {
		d.started, d.id = true, c.ID
		events = append(events, Created{ResponseID: c.ID})
	}
	if c.Usage != nil {
		d.usage = c.Usage.usage()
	}
	d.tier = cmp.Or(c.ServiceTier, d.tier)
	for _, ch := range c.Choices {
		if ch.Index != 0 {
			continue // kcodex asks for one choice
		}
		delta := ch.Delta
		if whole {
			delta = ch.Message
		}
		if delta != nil {
			more, err := d.piece(*delta, whole)
			if err != nil {
				return nil, err
			}
			events = append(events, more...)
		}
		if ch.FinishReason == "" {
			continue
		}
		d.finished = true
		switch ch.FinishReason {
		case "length", "content_filter":
			// Ended, but not whole: the output limit, or a filter. As
			// with Responses' response.incomplete, sending it again
			// cannot help (model.Classify).
			d.cut = &StreamError{Event: "response.incomplete", Code: ch.FinishReason,
				Message: "the reply stopped before it was finished (finish_reason " + ch.FinishReason + ")"}
		}
	}
	if d.cut != nil && d.usage != nil {
		d.cut.Usage, d.cut.ServiceTier = d.usage, d.tier
		return nil, d.cut
	}
	return events, nil
}

// piece adds a piece of the message, and returns its events: an item
// begun, a delta.
func (d *chatDecoder) piece(p chatDelta, whole bool) ([]Event, error) {
	var events []Event
	if text := cmp.Or(p.ReasoningContent, p.Reasoning); text != "" {
		if d.reasoning == nil {
			d.reasoning = d.begin(Item{Type: "reasoning"}, "rs")
			events = append(events, OutputItemAdded{Item: d.reasoning.item})
		}
		d.reasoning.text.WriteString(text)
		events = append(events, ReasoningTextDelta{ItemID: d.reasoning.item.ID, Delta: text})
	}
	if p.Content != "" {
		if d.message == nil {
			d.message = d.begin(Item{Type: "message", Role: "assistant"}, "msg")
			events = append(events, OutputItemAdded{Item: d.message.item})
		}
		d.message.text.WriteString(p.Content)
		events = append(events, OutputTextDelta{ItemID: d.message.item.ID, Delta: p.Content})
	}
	for i, tc := range p.ToolCalls {
		if whole && tc.Index == nil {
			tc.Index = &i
		}
		if tc.Type != "" && tc.Type != "function" {
			// kcodex sends function tools only; a call of any other kind
			// has nowhere to go. Codex skipped what it could not read.
			return nil, fmt.Errorf("decode chunk: a tool call of type %q: kcodex asks for function tools only", tc.Type)
		}
		n := d.index(tc)
		call, ok := d.calls[n]
		if !ok {
			call = d.begin(Item{Type: "function_call", CallID: tc.ID, Name: tc.Function.Name}, "fc")
			if d.calls == nil {
				d.calls, d.byID = map[int]*chatItem{}, map[string]int{}
			}
			d.calls[n] = call
			if tc.ID != "" {
				d.byID[tc.ID] = n
			}
			events = append(events, OutputItemAdded{Item: call.item})
		}
		// The name comes with the first piece; a server that sends it
		// again does not make it twice as long.
		if call.item.Name == "" {
			call.item.Name = tc.Function.Name
		}
		if call.item.CallID == "" && tc.ID != "" {
			call.item.CallID = tc.ID
			d.byID[tc.ID] = n
		}
		if tc.Function.Arguments != "" {
			call.text.WriteString(tc.Function.Arguments)
			events = append(events, FunctionCallArgumentsDelta{ItemID: call.item.ID, Delta: tc.Function.Arguments})
		}
	}
	return events, nil
}

// index is which call a piece is of: its index; without one, the call its
// id names; without that, a new call if it has an id, or else the call
// the last piece was of.
func (d *chatDecoder) index(tc chatToolCallDelta) int {
	switch n, seen := d.byID[tc.ID]; {
	case tc.Index != nil:
		d.last = *tc.Index
	case tc.ID != "" && seen:
		d.last = n
	case tc.ID != "":
		d.last = len(d.calls)
		for d.calls[d.last] != nil {
			d.last++
		}
	}
	return d.last
}

// begin starts an item, with an id of its own in the reply: the server
// gives its items none.
func (d *chatDecoder) begin(it Item, prefix string) *chatItem {
	it.ID = fmt.Sprintf("%s_%s_%d", prefix, cmp.Or(d.id, "chat"), len(d.items))
	ci := &chatItem{item: it}
	d.items = append(d.items, ci)
	return ci
}

// flush ends the reply: each item whole, in the order they began, then
// Completed. A call without a name is an error: there is no tool to run.
func (d *chatDecoder) flush() ([]Event, error) {
	if d.flushed {
		return nil, nil
	}
	d.flushed = true
	var events []Event
	if !d.started {
		events = append(events, Created{})
	}
	for _, ci := range d.items {
		it := ci.item
		text := ci.text.String()
		switch it.Type {
		case "reasoning":
			it.Content = []ContentPart{{Type: "reasoning_text", Text: text}}
		case "message":
			it.Status, it.Content = "completed", []ContentPart{{Type: "output_text", Text: text}}
		case "function_call":
			if it.Name == "" {
				return nil, fmt.Errorf("decode chunk: tool call %q has no name", it.CallID)
			}
			it.Status, it.Arguments = "completed", text
			if it.CallID == "" {
				it.CallID = "call_" + it.ID
			}
		}
		events = append(events, OutputItemDone{Item: it})
	}
	return append(events, Completed{ResponseID: d.id, Usage: d.usage, ServiceTier: d.tier}), nil
}
