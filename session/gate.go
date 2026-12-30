package session

import (
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/excerpt"
)

// Lesson 91: what a tool returns may be of any length. A command's output was
// cut from the day there was one (Lesson 50), a page found on the web and what
// a script shows as well, each by its own tool; the rest was not: a file read
// out, the names in a directory, an error, whatever a tool of the host's says.
// Three megabytes of log read with read_file went to the model as they were,
// 1.2 million tokens, and every request after that failed for it.
//
// So there is one gate, where the results go into the history, and no way
// around it: a tool written tomorrow need not know of it. It is there and not
// where a request is made: an item that goes out one way today and another
// tomorrow would lose the server's cache of all that follows it, and the turn
// after next may be on a model that keeps more, or less. Codex has the same
// two, and the one at the request too (ContextManager::process_item,
// for_prompt: core/src/context_manager/history.rs).

// throughGate returns items with the results of tools in them cut to what policy, of
// the model that called the tools, lets stay. Everything else stays as it is.
//
// What is a fifth longer than that at most is not cut (excerpt.Gate): a tool
// that cuts its output itself has added lines of its own since.
//
// Bytes that are no text are replaced here too. In a request they would be
// anyway, by the JSON encoder, and that of Go before 1.27 writes \ufffd for one,
// but the character itself where the text has a U+FFFD. The history has the
// byte; read back from the session's file, it has the character: the same
// request would go out with other bytes, and find nothing of its own in the
// cache.
//
// cuts are the results the model gets a part of, whoever cut them.
func throughGate(items []codexapi.Item, policy excerpt.Limit) (out []codexapi.Item, cuts []engine.OutputCut) {
	policy = excerpt.Set(policy)
	most := excerpt.Gate(policy)
	out = slices.Clone(items)
	for i := range out {
		it := &out[i]
		if !it.IsToolOutput() || it.Type == "tool_search_output" { // tools to call, and none is cut in half (Lesson 65)
			continue
		}
		it.Output = readable(it.Output)
		if !excerpt.Fits(it.Output, most) {
			if _, _, ok := it.Notice(); ok { // what it starts with says which script it is from (Lesson 73)
				it.Output = excerpt.Middle(it.Output, policy)
			} else {
				it.Output, it.Cut = excerpt.Warned(it.Output, policy)
			}
		}
		if it.OutputParts != nil {
			it.OutputParts = slices.Clone(it.OutputParts)
			for j := range it.OutputParts {
				it.OutputParts[j].Text = readable(it.OutputParts[j].Text)
			}
			if !excerpt.FitsParts(it.OutputParts, most) {
				it.OutputParts, it.Cut = excerpt.WarnedParts(it.OutputParts, policy)
			}
		}
		if it.Cut.Of > 0 {
			cuts = append(cuts, engine.OutputCut{CallID: it.CallID, Cut: it.Cut})
			it.Cut = codexapi.Cut{}
		}
	}
	return out, cuts
}

// readable is s with what is no UTF-8 in it replaced.
func readable(s string) string { return strings.ToValidUTF8(s, "\uFFFD") }
