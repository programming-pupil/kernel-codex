// Package dialect writes a conversation the way the server it goes to reads it.
// Lesson 108.
//
// The history of a session is in the words of OpenAI's Responses API: a call to a tool in
// a namespace, a call whose input is plain text, a search the server ran by itself, a
// change of effort. Another server, asked to go on from it, does one of three things with
// what it does not know. It reads it all the same. It answers 400, to this request and to
// every one after it, for they all have the thing in them. Or it takes the thing and leaves
// it out, and nobody hears of it: the model does not know that it has done what it did.
// gpt-6-luna was asked to go on after a refund, without the call that made it, and made it
// again, three times of three (2027-01-01).
//
// So what goes out is written anew, each time, from the history, which stays as it is: back
// at the server it came from, the conversation is what it was, down to the byte, and that
// server has it in its cache still (2,301 tokens of 2,356, after a turn elsewhere).
//
// What a server does not read is a Set. What becomes of each Kind in it is said there. The
// rule is: what was done stays, as a call and its result, which every server knows; what
// only says how things are now (the effort, the tools) is folded into the request.
//
// Codex writes the same to every server, but for a few fields (build_responses_request,
// core/src/client.rs), and has a session resumed go on with the provider it was with.
package dialect

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Set is what a server does not read: the Kinds in it. It reads all else. The zero Set is a
// server that reads all there is.
type Set uint32

// The kinds of thing in a request that not every server reads. Each is a Set of one.
const (
	// Namespaces: a tool in a namespace, and a call to one (Lesson 47). Both are written with
	// one name, orders__refund: letters, digits, _ and -, 64 characters at most.
	Namespaces Set = 1 << iota
	// CustomTools: a tool whose input is plain text, its calls and their results (Lesson 56).
	// They become a function's, whose one argument, input, is the text.
	CustomTools
	// WebSearches: a search the server ran by itself (Lesson 63). It becomes a call and a
	// result that says what is known of it: that it was run, and that what it found is not
	// kept. A request without the server's web_search tool has them so for any server.
	WebSearches
	// ToolSearches: the tool that finds tools, its calls, and what was found (Lesson 65). It
	// becomes a function; the tools it found go with the request's.
	ToolSearches
	// Efforts: a change of effort in the middle of a conversation (Lesson 24). It is left out,
	// and the request's own effort is the last of them.
	Efforts
	// ToolLists: the tools told of in the conversation (Lessons 25 and 85), and with them
	// Responses Lite. All of it is left out, and the tools go in the request's tools field.
	ToolLists
	// LoneOutputs: the output of a tool that nobody called, what a program brings (Lesson 82).
	// It becomes a message of the user's, between marks that say it is from elsewhere.
	LoneOutputs
	// SecondOutputs: one more output of a call that has one, what a script says by itself
	// (Lesson 73). It becomes the result of a call that asks after the script.
	SecondOutputs
	// PlainThoughts: what a model thought, in words that anybody can read: Chat Completions has
	// them so (Lesson 31), and Ollama, which puts them where OpenAI's are sealed. They are left
	// out. OpenAI's own API is the one that refuses them, either kind (gpt-6-luna, 2027-01-01).
	PlainThoughts
	// DeveloperRole: a message from "developer". It is one from "system" then.
	DeveloperRole
	// LongCallIDs: a call_id of more than 64 characters. It becomes a short one, the same each
	// time. One with other signs in it than _ and - OpenAI's takes: "functions.orders__refund:0"
	// (2027-01-01).
	LongCallIDs
	// CallIDsOver9: a call_id that is not exactly nine letters and digits, which is all that
	// Mistral's models take, as opencode has it (packages/ai/src/protocols/openai-chat.ts).
	CallIDsOver9
	// Apart: the results of a reply's calls anywhere else than right behind the reply.
	Apart

	end
)

// ChatCompletions is what no server reads that speaks Chat Completions only: its API has no
// place for it. A model's thoughts in words it does read.
const ChatCompletions = Namespaces | CustomTools | WebSearches | ToolSearches | Efforts | ToolLists | LoneOutputs | SecondOutputs | Apart

var names = map[Set]string{
	Namespaces:    "namespaces",
	CustomTools:   "custom_tools",
	WebSearches:   "web_searches",
	ToolSearches:  "tool_searches",
	Efforts:       "effort_updates",
	ToolLists:     "tool_lists",
	LoneOutputs:   "lone_outputs",
	SecondOutputs: "second_outputs",
	PlainThoughts: "plain_thoughts",
	DeveloperRole: "developer_role",
	LongCallIDs:   "long_call_ids",
	CallIDsOver9:  "call_ids_over_9",
	Apart:         "results_apart",
}

// Has says whether all of k is in s.
func (s Set) Has(k Set) bool { return s&k == k }

// Kinds are the kinds in s, one by one, in the order of the constants.
func (s Set) Kinds() []Set {
	var out []Set
	for k := Set(1); k < end; k <<= 1 {
		if s.Has(k) {
			out = append(out, k)
		}
	}
	return out
}

// String is the names of the kinds in s, as a config has them: "namespaces, custom_tools".
func (s Set) String() string {
	var out []string
	for _, k := range s.Kinds() {
		out = append(out, names[k])
	}
	return strings.Join(out, ", ")
}

// Named is the Set of the kinds called so in a config; ok is false if one is none.
func Named(kinds []string) (s Set, ok bool) {
	for _, name := range kinds {
		k := Set(0)
		for one, n := range names {
			if n == name {
				k = one
			}
		}
		if k == 0 {
			return 0, false
		}
		s |= k
	}
	return s, true
}

// Request is as much of a request as depends on what the server reads.
type Request struct {
	Input []codexapi.Item
	Tools []codexapi.Tool
	// Lite asks for it in Responses Lite's way, and Declared says that Input tells of the
	// tools (model.Prompt).
	Lite, Declared bool
	// Effort is the request's own: how hard the model is to think.
	Effort string
}

// Write is r for a server that does not read what is in s. Of a longer conversation it
// writes the beginning as it wrote it before, so that what the server has in its cache stays
// good; and what it has written it leaves as it is. Nothing that r points to is changed.
//
// back is for the reply.
func (s Set) Write(r Request) (_ Request, back Names, done Tally) {
	if !slices.ContainsFunc(r.Tools, codexapi.Tool.Hosted) {
		// OpenAI's own server ended requests that had a search and not the tool with an
		// error (Codex issue 51962). Till now kcodex left the search out. Asked what it had
		// searched for, gpt-6-luna said then that it had searched for nothing (2027-01-01).
		s |= WebSearches
	}
	w := writer{not: s, tally: Tally{}}
	r = w.asNow(r)
	w.names = nameAll(r, s)
	in := make([]codexapi.Item, 0, len(r.Input))
	for _, it := range r.Input {
		in = append(in, w.item(it)...)
	}
	if s.Has(Apart) {
		in = together(in)
	}
	r.Input, r.Tools = in, w.tools(r.Tools)
	return r, w.names, w.tally
}

// Tally is how many things of each kind a request had that were written another way, or left
// out.
type Tally map[Set]int

// String is t for a person: "2 calls of custom tools, 1 web search".
func (t Tally) String() string {
	var parts []string
	for i, name := range words {
		switch n := t[Set(1)<<i]; {
		case n == 1:
			parts = append(parts, "1 "+name[0])
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, name[1]))
		}
	}
	return strings.Join(parts, ", ")
}

// words are what one, and many, of each kind are called, in the order of the kinds.
var words = [][2]string{
	{"call to a tool in a namespace", "calls to tools in a namespace"},
	{"call of a custom tool", "calls of custom tools"},
	{"web search", "web searches"},
	{"search for tools", "searches for tools"},
	{"change of effort", "changes of effort"},
	{"list of tools", "lists of tools"},
	{"output that nobody called for", "outputs that nobody called for"},
	{"note from a running script", "notes from running scripts"},
	{"thought in plain text", "thoughts in plain text"},
	{"developer message", "developer messages"},
	{"call_id", "call_ids"},
	{"call_id", "call_ids"},
	{"result apart from its call", "results apart from their calls"},
}

// Kinds are the kinds in t.
func (t Tally) Kinds() (s Set) {
	for k, n := range t {
		if n > 0 {
			s |= k
		}
	}
	return s
}
