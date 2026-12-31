package dialect

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
)

// The words that stand for what is not there. What was searched for is in the call, and again in
// the result: without that gpt-6-luna, asked for the words, in a session with some more in it,
// said that nothing had been searched for, and with it gave them, two times each (2027-01-01).
const (
	searchKept = "The model service ran this search itself. What it found is not kept here: the answer that follows was written with it."
	toolsFound = "These are among your tools now: "
	noneFound  = "No tool was found."
	textOfTool = "The text to give the tool, as it is."
)

// writer writes the items of one request.
type writer struct {
	not      Set
	names    Names
	tally    Tally
	found    []codexapi.Tool // what searches found, for the request's tools
	answered map[string]bool // the calls that have an output by now
	said     int             // how many outputs were a second one
	searches int
}

// asNow takes out of r what says how things are, and not what was done, and has the request
// itself say how they are now.
func (w *writer) asNow(r Request) Request {
	if w.not.Has(ToolLists) {
		n := len(r.Input)
		r.Input, r.Declared, r.Lite = slices.DeleteFunc(slices.Clone(r.Input), fragment.AboutTools), false, false
		w.count(ToolLists, n-len(r.Input))
	}
	if w.not.Has(Efforts) {
		var in []codexapi.Item
		for _, it := range r.Input {
			if it.Type != "configuration_update" {
				in = append(in, it)
				continue
			}
			r.Effort = it.Reasoning.Effort
			w.count(Efforts, 1)
		}
		r.Input = in
	}
	return r
}

func (w *writer) count(k Set, n int) {
	if n > 0 {
		w.tally[k] += n
	}
}

// item is it, as the server reads it: one item, most of the time.
func (w *writer) item(it codexapi.Item) []codexapi.Item {
	switch {
	case it.Type == "web_search_call" && w.not.Has(WebSearches):
		w.count(WebSearches, 1)
		w.searches++
		return pair(fmt.Sprintf("web_search_%d", w.searches), w.not, "web_search", object(it.Action), searched(it.WebSearchAction())+searchKept)
	case it.Type == "tool_search_call" && w.not.Has(ToolSearches):
		w.count(ToolSearches, 1)
		return one(codexapi.Item{Type: "function_call", CallID: w.not.callID(it.CallID),
			Name: w.names.of("", codexapi.ToolSearchTool), Arguments: object(json.RawMessage(it.Arguments))})
	case it.Type == "tool_search_output":
		return one(w.search(it))
	case it.IsToolCall():
		return one(w.call(it))
	case it.IsToolOutput():
		return w.output(it)
	case it.IsContextOutput() && w.not.Has(LoneOutputs):
		w.count(LoneOutputs, 1)
		return one(fromElsewhere(it))
	case it.IsContextOutput() && w.not.Has(Namespaces):
		it.Namespace = "" // no tool of that name is there: nothing to tell apart
	case it.Type == "reasoning" && w.not.Has(PlainThoughts) && (slices.ContainsFunc(it.Content, isPlain) || unsealed(it)):
		w.count(PlainThoughts, 1)
		if it.EncryptedContent == "" || unsealed(it) {
			return nil
		}
		it.Content = nil
	case it.Type == "message" && it.Role == "developer" && w.not.Has(DeveloperRole):
		it.Role = "system" // nothing is lost: not counted
	}
	return one(it)
}

// searched says what the server did, in a search it ran by itself; "" if the item does not.
func searched(a codexapi.WebSearchAction) string {
	switch {
	case a.Type == codexapi.ActionOpenPage && a.URL != "":
		return "The page " + a.URL + " was opened. "
	case a.Type == codexapi.ActionFindInPage && a.URL != "" && a.Pattern != "":
		return fmt.Sprintf("The page %s was searched for %q. ", a.URL, a.Pattern)
	}
	if a.Query != "" && !slices.Contains(a.Queries, a.Query) {
		a.Queries = append([]string{a.Query}, a.Queries...)
	}
	if len(a.Queries) == 0 {
		return ""
	}
	return fmt.Sprintf("The web was searched for %s. ", quoted(a.Queries))
}

func quoted(words []string) string {
	var out []string
	for _, w := range words {
		out = append(out, strconv.Quote(w))
	}
	return strings.Join(out, ", ")
}

func one(it codexapi.Item) []codexapi.Item { return []codexapi.Item{it} }

func isPlain(p codexapi.ContentPart) bool { return p.Type == "reasoning_text" }

// unsealed says whether a thought has, where the server that made it seals it up, the very words
// that can be read beside it. Ollama writes them all so ("Plain text for now",
// openai/responses.go). OpenAI's server cannot open that, and refuses the request; and as a
// thought that cannot be opened it would take all the others with it, OpenAI's own too (Lesson 103).
func unsealed(it codexapi.Item) bool {
	var summary, content strings.Builder
	for _, p := range it.Summary {
		summary.WriteString(p.Text)
	}
	for _, p := range it.Content {
		content.WriteString(p.Text)
	}
	return it.Type == "reasoning" && it.EncryptedContent != "" && (it.EncryptedContent == summary.String() || it.EncryptedContent == content.String())
}

// pair is a call that nobody made in this way, and its result.
func pair(id string, not Set, name, arguments, output string) []codexapi.Item {
	id = not.callID(id)
	return []codexapi.Item{{Type: "function_call", CallID: id, Name: name, Arguments: arguments}, codexapi.FunctionCallOutput(id, output)}
}

// object is raw, if it is a JSON object, and else {}: servers refuse other arguments.
func object(raw json.RawMessage) string {
	if raw = bytes.TrimSpace(raw); !json.Valid(raw) || raw[0] != '{' {
		return "{}"
	}
	return string(raw)
}

func (w *writer) call(it codexapi.Item) codexapi.Item {
	id := w.not.callID(it.CallID)
	if id != it.CallID {
		w.count(w.not.idKind(), 1)
	}
	it.CallID = id
	if it.Type == "custom_tool_call" && w.not.Has(CustomTools) {
		w.count(CustomTools, 1)
		it = codexapi.Item{Type: "function_call", CallID: it.CallID, Namespace: it.Namespace, Name: it.Name, Arguments: arguments(it.Input)}
	}
	if w.not.Has(Namespaces) {
		if it.Namespace != "" {
			w.count(Namespaces, 1)
		}
		it.Namespace, it.Name = "", w.names.of(it.Namespace, it.Name)
	}
	return it
}

// arguments are text as the arguments of a function that stands for a custom tool.
func arguments(text string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // <, > and & as they are: a patch has many
	_ = enc.Encode(textArgs{text})
	return strings.TrimSuffix(b.String(), "\n")
}

func (w *writer) output(it codexapi.Item) []codexapi.Item {
	id := it.CallID
	if w.answered == nil {
		w.answered = map[string]bool{}
	}
	again := w.answered[id]
	w.answered[id] = true
	if it.Type == "custom_tool_call_output" && w.not.Has(CustomTools) {
		it.Type = "function_call_output"
	}
	it.CallID = w.not.callID(id)
	if cell, _, ok := it.Notice(); ok && again && w.not.Has(SecondOutputs) {
		// Written as if the model had asked after the script, cell, just then: a call of
		// wait, which it has if a script can run on. As a "user" message the words would be
		// sent with less ado, and would be the user's. Lesson 73.
		w.said++
		w.count(SecondOutputs, 1)
		asks := pair(fmt.Sprintf("%s%d", asksAfter, w.said), w.not, "wait", fmt.Sprintf(`{"cell_id":"%d"}`, cell), "")
		it.Type, it.CallID = asks[1].Type, asks[1].CallID
		return []codexapi.Item{asks[0], it}
	}
	return one(it)
}

// asksAfter begins the call_id of a call that stands before what a script said by itself.
const asksAfter = "notice_"

// AsksAfter says whether it is such a call. The model may have spoken last before it, a while
// ago, and the server has that in its cache: the call is to be no part of that.
func AsksAfter(it codexapi.Item) bool {
	return it.Type == "function_call" && it.Name == "wait" && strings.HasPrefix(it.CallID, asksAfter)
}

// fromElsewhere is it, an output without a call, as a message of the user's between marks.
func fromElsewhere(it codexapi.Item) codexapi.Item {
	r := it.Result()
	msg := fragment.HostContext(it.Name, r.String(), false) // Lesson 82
	for _, p := range r.Parts {
		if p.Type == "input_image" {
			msg.Content = append(msg.Content, p)
		}
	}
	return msg
}

// search is it, what a search for tools found. To a server that does not know searches it is
// a list of names, and the tools go with the request's; to one that does not know namespaces
// either, or custom tools, they are written as those are.
func (w *writer) search(it codexapi.Item) codexapi.Item {
	found := it.LoadedTools()
	if !w.not.Has(ToolSearches) {
		if len(found) > 0 && (w.not.Has(Namespaces) || w.not.Has(CustomTools)) {
			id := it.CallID
			it = it.WithLoadedTools(w.tools(found))
			it.CallID = id
		}
		it.CallID = w.not.callID(it.CallID)
		return it
	}
	w.found = append(w.found, found...)
	var called []string
	each(found, w.not, func(t tool, _ codexapi.Item) {
		name := w.names.of(t.space, t.name)
		if t.space != "" && !w.not.Has(Namespaces) {
			name = t.space + "." + name // two of them may have a find
		}
		called = append(called, name)
	})
	text := noneFound
	if len(called) > 0 {
		text = toolsFound + strings.Join(called, ", ")
	}
	return codexapi.FunctionCallOutput(w.not.callID(it.CallID), text)
}

// tools are ts, and what searches found that is not among them, as the server takes them.
func (w *writer) tools(ts []codexapi.Tool) []codexapi.Tool {
	if !w.not.Has(Namespaces) && !w.not.Has(CustomTools) && !w.not.Has(ToolSearches) {
		return ts
	}
	l := list{at: map[string]int{}}
	for _, t := range slices.Concat(ts, w.found) {
		switch {
		case t.Type != "namespace":
			l.add(w.tool("", t))
		case !w.not.Has(Namespaces):
			fns := slices.Clone(t.Tools)
			for i, fn := range fns {
				fns[i] = w.tool(t.Name, fn)
			}
			t.Tools = fns
			l.add(t)
		default:
			for i, fn := range t.Tools {
				fn = w.tool(t.Name, fn)
				if i == 0 && t.Description != "" { // what is said of all of them, once
					fn.Description = t.Name + ": " + t.Description + "\n\n" + fn.Description
				}
				l.add(fn)
			}
		}
	}
	return l.tools
}

// tool is t, of the namespace space, as the server takes it.
func (w *writer) tool(space string, t codexapi.Tool) codexapi.Tool {
	if t.Hosted() {
		return t
	}
	if w.not.Has(Namespaces) {
		t.Name = w.names.of(space, t.Name)
	}
	switch {
	case t.Type == "custom" && w.not.Has(CustomTools):
		t = codexapi.FunctionTool(t.Name, t.Description, textSchema)
	case t.Type == codexapi.ToolSearchTool && w.not.Has(ToolSearches):
		t = codexapi.FunctionTool(t.Name, t.Description, t.Parameters)
	}
	if w.not.Has(ToolSearches) {
		t.DeferLoading = false
	}
	return t
}

// list are tools, each once: what a search found may be among the others by now.
type list struct {
	tools []codexapi.Tool
	at    map[string]int
}

func (l *list) add(t codexapi.Tool) {
	i, ok := l.at[t.Type+" "+t.Name]
	if !ok {
		l.at[t.Type+" "+t.Name] = len(l.tools)
		l.tools = append(l.tools, t)
		return
	}
	if t.Type != "namespace" {
		return
	}
	for _, fn := range t.Tools { // more of a namespace that is there
		if !slices.ContainsFunc(l.tools[i].Tools, func(o codexapi.Tool) bool { return o.Name == fn.Name }) {
			l.tools[i].Tools = append(l.tools[i].Tools, fn)
		}
	}
}

var textSchema = json.RawMessage(`{"type":"object","properties":{"input":{"type":"string","description":"` + textOfTool + `"}},"required":["input"],"additionalProperties":false}`)
