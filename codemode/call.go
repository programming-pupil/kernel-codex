package codemode

import (
	"context"
	"encoding/json"
)

// Tool is a tool as a script has it: tools.Name(input).
type Tool struct {
	Name string
	// Text says it takes a string, which Call gets as it is. Else it takes
	// an object, which Call gets as JSON, "{}" if the script gave nothing.
	Text bool
	// Call starts a call, and returns what waits for its reply. The script
	// stands still until Call returns, so calls start in the order the
	// script made them; it goes on while they run, side by side as far as
	// Call allows. Once ctx ends, wait must return soon.
	Call func(ctx context.Context, input string) (wait func() Reply)
	// Doc is what there is to read of the tool, for a script that looks
	// through ALL_TOOLS. It is asked when one does. Lesson 71.
	Doc func() string
}

// Reply is what came of a call.
type Reply struct {
	// Data is the result as JSON, and the script gets its value; nil: the
	// script gets Text, a string.
	Data json.RawMessage
	Text string
	// Failed says that the call failed, and Text why: the script gets an
	// Error, thrown where it awaits the call.
	Failed bool
}

// Called is a call a script made.
type Called struct {
	Name   string
	Failed bool
	// Late says the script was over before the call was: it never got
	// what the tool said.
	Late bool
	// Running says there is no reply yet: the script is not over either.
	// Lesson 72.
	Running bool
	// Text is what the tool said, of a call that failed or was late.
	Text string
}

// known is what the engine knows of ts.
func known(ts []Tool) []tool {
	out := make([]tool, len(ts))
	for i, t := range ts {
		out[i] = tool{t.Name, t.Text, t.Doc != nil}
	}
	return out
}
