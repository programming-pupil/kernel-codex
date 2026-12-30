package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/inputview"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 87: what kcodex knows of who wrote what, and the model does not see.

// noteWidth is how much of what a part says printNotes shows.
const noteWidth = 48

// printNotes prints a line for each part of each item of input: in whose voice
// it is, what it is and who wrote it, by its note, and how it starts. A part
// without a note is from the file of a kcodex before Lesson 87: of that it says
// what kcodex takes it for, with a question mark.
func printNotes(w io.Writer, input []codexapi.Item) {
	calls := map[string]int{}
	for i, it := range input {
		at := fmt.Sprintf("%02d", i)
		if it.Type != "message" || it.Role == "assistant" { // of these there are no notes: their type says it
			text := strings.TrimPrefix(inputview.Item(it, calls), it.Type)
			if it.Type == "message" {
				_, text, _ = strings.Cut(text, ": ")
			}
			kind, by := it.Type, "the model"
			switch key, ok := fragment.HostKey(it); {
			case ok:
				kind, by, text = "context: "+key, "the program", it.Result().String()
			case it.Type == "additional_tools":
				by = "kcodex"
			case strings.HasSuffix(it.Type, "_output"):
				by = "a tool"
			}
			noteLine(w, at, it.Role, kind, by, strings.TrimPrefix(text, ":"))
			continue
		}
		for j, p := range it.Content {
			part := at
			if len(it.Content) > 1 {
				part += fmt.Sprintf(".%d", j)
			}
			text := p.Text
			if p.Type == "input_image" {
				text = "(a picture)"
			}
			kind, by := noteOf(it, j)
			noteLine(w, part, it.Role, kind, by, text)
		}
	}
}

func noteLine(w io.Writer, at, role, kind, by, text string) {
	text = inputview.Clip(strings.Join(strings.Fields(text), " "), noteWidth)
	fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("%-5s %-10s %-38s %-18s %s", at, role, kind, by, text), " "))
}

// noteOf is what part j of the message it is, and who wrote it, for a person.
func noteOf(it codexapi.Item, j int) (kind, by string) {
	switch {
	case it.Notes == nil && userinput.ByUser(it):
		return "no note", "you?"
	case it.Notes == nil:
		return "no note", "kcodex?"
	case len(it.Notes) != len(it.Content):
		return fmt.Sprintf("%s for %s", plural(len(it.Notes), "note"), plural(len(it.Content), "part")), "unknown"
	}
	n := it.Notes[j]
	switch n.By.Type {
	case codexapi.ByUser:
		by = "you"
	case codexapi.ByHarness:
		by = "kcodex"
	case codexapi.ByInstructions:
		by = "config.toml"
	case codexapi.ByAdmin:
		by = "the administrator"
	case codexapi.ByAgentsMD:
		by = "AGENTS.md"
	case codexapi.ByProgram:
		by = "the program"
	case codexapi.ByTool:
		by = "tool: " + n.By.Namespace
	case "":
		by = codexapi.ByUnknown
	default: // of a later version
		by = n.By.Type
	}
	return n.Kind, by
}
