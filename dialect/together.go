package dialect

import (
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// together is items with the results of a reply's calls right behind the calls. In Chat
// Completions an assistant message with calls is followed by one "tool" message for each,
// and OpenAI's answers 400 to anything in between. What the model said between two calls
// goes before the first; what anybody else said before all the results were there, after the
// last.
func together(items []codexapi.Item) []codexapi.Item {
	out := make([]codexapi.Item, 0, len(items))
	var later []codexapi.Item
	open := map[string]bool{} // the calls without a result
	calls, results := 0, 0    // where in out the calls begin that are open, and their results
	closed := func() {
		if len(open) == 0 {
			out, later = append(out, later...), nil
		}
	}
	for _, it := range items {
		switch {
		case it.IsToolCall():
			if len(open) == 0 {
				calls, results = len(out), len(out)
			}
			out = slices.Insert(out, results, it)
			results++
			open[it.CallID] = true
		case it.IsToolOutput() && open[it.CallID]:
			out = append(out, it)
			delete(open, it.CallID)
			closed()
		case len(open) == 0:
			out = append(out, it)
		case it.Type == "reasoning" || it.Type == "message" && it.Role == "assistant":
			out = slices.Insert(out, calls, it)
			calls++
			results++
		default:
			later = append(later, it)
		}
	}
	return append(out, later...)
}
