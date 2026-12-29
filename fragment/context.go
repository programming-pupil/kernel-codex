package fragment

import "strings"

// Lesson 82: what a program brings with a turn, under a name of its own, the
// key: the file that is open, the ticket the user looks at. The marks are made
// of the key; so there is no Kind for each.

// External is text between the marks of something from outside, in a message of
// the user's, for a model or an API that takes no tool output without a call.
// Codex's ContextualUserFragment (context-fragments/src/additional_context.rs).
func External(key, text string) string { return keyed("external_"+key, text) }

// keyed is text between the marks of name. A closing mark in text is spelled
// another way: whoever wrote the page could end the frame there, and go on in
// the user's voice. That stops the letter of it, and a model does not read by
// the letter: it is still for the model to see through the page. Codex leaves
// text as it is ("Values are not escaped", openai/codex#24154).
func keyed(name, text string) string {
	end := "</" + name + ">"
	return "<" + name + ">" + strings.ReplaceAll(text, end, "<\\/"+name+">") + end
}
