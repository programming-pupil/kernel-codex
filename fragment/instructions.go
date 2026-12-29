package fragment

import "strings"

// Lesson 82: instructions that somebody adds to the prompt, and that hold for
// the whole session. Where a message stands is one thing, in whose voice it
// speaks another, and the voice counts first. gpt-6-luna was to write a
// function with a comment, and was told by two to write it in two languages,
// by each of the two in each. Of a developer message and AGENTS.md, a user
// message, it did as the developer message said, 8 times of 8, first or last.
// Of two developer messages, as the last one said, 8 of 8.
//
// So what goes in here is not to be spoken over: the user who had it in their
// developer_instructions, and asked for the other language in the chat, did not
// get it either, 0 of 4; from AGENTS.md they did, 2 of 2.

// ForUser are the Words of text, the user's own developer_instructions. "":
// there are none.
//
// Codex sends the text bare, and only as a context window starts: a session
// resumed with others goes on by the old (assemble_initial_context,
// core/src/session/mod.rs). The marks are kcodex's, for it to find in the
// history what it said.
func ForUser(text string) Words {
	return standing(text, "These developer instructions replace all previously provided developer instructions.",
		"The previously provided developer instructions no longer apply.")
}

// standing are the Words of text, with replaces before it when it takes the
// place of another.
func standing(text, replaces, gone string) Words {
	w := Words{Gone: "\n" + gone + "\n"}
	if text = strings.TrimSpace(strings.ToValidUTF8(text, "\uFFFD")); text != "" {
		w.First, w.Next = "\n"+text+"\n", "\n"+replaces+"\n\n"+text+"\n"
	}
	return w
}
