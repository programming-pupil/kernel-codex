package codexapi

import (
	"slices"
	"strings"
)

// Lesson 59: up to here a tool's result was a string, all the way from the
// tool to the request. A picture is not one: put in it as base64, it is
// thousands of tokens the model cannot see anything in. The API takes an
// array there too, of pieces of text and of pictures.

// Result is what a tool gives the model: Text, or, when text is not all of
// it, Parts, in the order the model is to read them. One of the two, never
// both. Codex's FunctionCallOutputBody (protocol/src/models.rs).
//
// The result of a tool_search is Tools: functions, and namespaces of
// functions, for the model to call from here on. Its Text, if it has one,
// says for people why there are none; the model does not get it (ToolResult).
// Lesson 65.
//
// Data is the same result for a program that reads it as data, a script
// (Lesson 70): what is a sentence in Text, "Process exited with code 1", is
// a field there. nil: Text or Parts is all there is. It is written as JSON,
// as the tool's OutputSchema says, and never sent. Codex: ToolOutput's
// code_mode_result, beside to_response_item.
//
// Cut says how much of it the tool left out, if it did. Lesson 91.
type Result struct {
	Text  string
	Parts []ContentPart
	Tools []Tool
	Data  any
	Cut   Cut
}

// Cut says that the model does not get all that a tool returned: what is in the
// middle was left out, to spare tokens (package excerpt). It is for whoever
// watches: the model reads as much in the result itself. The numbers of tokens
// are guesses. Lesson 91.
type Cut struct {
	Of   int // tokens there were; 0: nothing was left out
	Read int // tokens the model gets of them
	// Lines is how many lines there were; 0 if some were gone before anybody
	// counted.
	Lines int
	// File has all of it, or the start if there was too much to save: the model
	// is told, and can look there. NotSaved says why there is none, or why not
	// all is in it; "" with no File: it was not to be saved. Lesson 92.
	File, NotSaved string
}

// TextPart is a piece of text in a Result.
func TextPart(text string) ContentPart { return ContentPart{Type: "input_text", Text: text} }

// ImagePart is a picture in a Result, as a data URL (images.DataURL).
func ImagePart(dataURL string) ContentPart {
	return ContentPart{Type: "input_image", ImageURL: dataURL}
}

// HasImage says whether there is a picture in r.
func (r Result) HasImage() bool {
	return slices.ContainsFunc(r.Parts, func(p ContentPart) bool { return p.Type == "input_image" })
}

// String is r for whoever reads text only: a log, a person at a terminal.
// A picture is "[image]" there, and its base64 nowhere. It is not for the
// model: what it says of a picture is that there was one.
func (r Result) String() string {
	if len(r.Tools) > 0 { // Lesson 65
		return r.foundTools()
	}
	if r.Parts == nil {
		return r.Text
	}
	lines := make([]string, len(r.Parts))
	for i, p := range r.Parts {
		lines[i] = p.Text
		if p.Type == "input_image" {
			lines[i] = "[image]"
		}
	}
	return strings.Join(lines, "\n")
}

// ToolResult is the program's answer to call, of the call's own kind:
// ToolOutput for a result that may be more than text.
func ToolResult(call Item, r Result) Item {
	if call.Type == "tool_search_call" { // Lesson 65
		return toolSearchOutput(call, r)
	}
	kind := "function_call_output"
	if call.Type == "custom_tool_call" {
		kind = "custom_tool_call_output"
	}
	return Item{Type: kind, CallID: call.CallID, Output: r.Text, OutputParts: r.Parts, Cut: r.Cut}
}

// Result is the result it holds, if it answers a call.
func (it Item) Result() Result {
	return Result{Text: it.Output, Parts: it.OutputParts, Tools: it.LoadedTools()}
}
