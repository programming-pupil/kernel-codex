package compact

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/hostcontext"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 100: what the model was given once, and nobody keeps for it. A command that runs
// on can be asked how it is (Lesson 99); a tool it had found is in the history or nowhere.
// Nothing about these changes, they are only forgotten; so the question of each is what is
// cheapest: to leave it as it stands, to say where it can be had again, or to let the
// model look for it as it did the first time.

// MostTools is how many of the tools that the model found and called stay: the last called.
// A search costs a request, and so does each tool that turns out to be needed; one that is
// not costs what its description takes, in every request.
const MostTools = 8

// asIs is what in items stays as it is, each where it stood, by its place: a message, or a
// call and its output. It takes no more than room tokens, and what is left of that is
// returned.
//
// What cannot be had again comes first. That is what the program brought and holds still:
// the file that is open, the ticket (hostcontext.InForce). It said so once, and will not
// say it again as long as nothing changes. It stands where the user's words about it
// stand. Codex keeps it too (restore_compacted_items, core/src/state/additional_context.rs).
// If there is no room for it even so, the client is told (engine.Still.Lost).
// Then the tools (loads); then what the model has not looked at yet (unseen). Of each the
// latest first.
func asIs(items []codexapi.Item, room int64) (map[int][]codexapi.Item, int64) {
	at := map[int][]codexapi.Item{}
	for _, i := range slices.Backward(hostcontext.InForce(items)) {
		if n := tokencount.Item(items[i]); n <= room {
			at[i], room = items[i:i+1:i+1], room-n
		}
	}
	stays := func(outputs map[string]codexapi.Item) {
		for i, it := range slices.Backward(items) {
			out, ok := outputs[it.CallID]
			if !ok || !it.IsToolCall() {
				continue
			}
			it.ID, out.ID = "", "" // the server knows them by what came before them, and that is gone
			if n := tokencount.Item(it) + tokencount.Item(out); n <= room {
				at[i], room = []codexapi.Item{it, out}, room-n
			}
		}
	}
	stays(loads(items))
	stays(unseen(items))
	return at, room
}

// unseen are the calls in items that brought a picture nobody has answered yet: by the
// call's id, the output. The conversation was made short within a turn, just as it came;
// or the user stopped the turn there. Of what a command printed, the summary has what
// matters: it is written with all of it in view. A picture is not words, and its writer
// was not asked what is on it.
//
// Codex keeps the messages of other agents that way, not pictures, and says why better: "Delivery
// is proven only by a regular inference checkpoint, never by compactor output"
// (core/src/compact_pending_input.rs).
func unseen(items []codexapi.Item) map[string]codexapi.Item {
	out := map[string]codexapi.Item{}
	for _, it := range slices.Backward(items) {
		if it.Role == "assistant" || it.Type == "reasoning" || it.IsToolCall() {
			break
		}
		if it.IsToolOutput() && it.Result().HasImage() {
			out[it.CallID] = it
		}
	}
	return out
}

// loads are the searches in items that found a tool the model called then: by the call's
// id, what each gave, with those tools alone, MostTools in all.
//
// The server knows a tool that was looked for by the output of the search, and by nothing
// else ("keep your existing input history", says OpenAI's guide to tool search). With that
// gone, gpt-6-luna searched again, 4 requests for a refund that takes 2, 2 times of 2. Told
// the names of the two it had used, it searched all the same, 2 times of 2: a name is not
// the way a tool is called. With what the search had given, less the 9 tools it had not
// touched, it called the right one at once, 2 times of 2.
//
// What was found and not called goes: that the model passed it over says something, and a
// search is there to find it again. What a summary left standing before was called before
// that, and the calls are gone: it counts as called, longest ago.
//
// Codex keeps none, and the search is done again. Claude Code tells the names (2.1.337:
// "Claude now knows which tools it had loaded and can load them again").
func loads(items []codexapi.Item) map[string]codexapi.Item {
	last := fragment.Last(items, fragment.ConversationSummary)
	from := map[string]string{} // by the tool's name, the search that gave it last
	for _, it := range items {
		for _, name := range loaded(it) {
			from[name] = it.CallID
		}
	}
	var called []string // the last one first
	note := func(name string) {
		if from[name] != "" && !slices.Contains(called, name) {
			called = append(called, name)
		}
	}
	for i, it := range slices.Backward(items) {
		if it.IsToolCall() {
			note(it.QualifiedName())
		}
		if i < last {
			for _, name := range loaded(it) {
				note(name)
			}
		}
	}
	called = called[:min(len(called), MostTools)]
	out := map[string]codexapi.Item{}
	for _, it := range items {
		if it.Type != "tool_search_output" {
			continue
		}
		var ts []codexapi.Tool
		for _, t := range it.LoadedTools() {
			stays := func(space string, fn codexapi.Tool) bool {
				name := codexapi.QualifiedName(space, fn.Name)
				return slices.Contains(called, name) && from[name] == it.CallID
			}
			if t.Type != "namespace" {
				if stays("", t) {
					ts = append(ts, t)
				}
				continue
			}
			t.Tools = slices.DeleteFunc(t.Tools, func(fn codexapi.Tool) bool { return !stays(t.Name, fn) })
			if len(t.Tools) > 0 {
				ts = append(ts, t)
			}
		}
		if len(ts) > 0 {
			out[it.CallID] = it.WithLoadedTools(ts)
		}
	}
	return out
}

// loaded are the names of the tools that it gives, if it is what a search found.
func loaded(it codexapi.Item) (names []string) {
	for _, t := range it.LoadedTools() {
		names = append(names, t.QualifiedNames()...)
	}
	return names
}
