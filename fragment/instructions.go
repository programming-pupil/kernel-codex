package fragment

import (
	"fmt"
	"strings"
)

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

// ForModel are the Words of text, the instructions a session starts with, for
// when others take their place: the user has gone on to another model, which
// has a prompt of its own. "": it has none. Lesson 84.
//
// The words are Codex's for a session that keeps its instructions in the
// history, as kcodex does (context/model_instructions.rs), but for one line:
// "The current model is …". Said once, it would have to be kept right, for
// each change to a model whose prompt is the same. Where Codex keeps the
// instructions beside the history it says <model_switch>, "Please continue the
// conversation according to the following instructions": it does not say what
// becomes of those before.
func ForModel(text string) Words {
	return standing(text, "The following instructions replace the previous base instructions:",
		"The previous base instructions no longer apply. No replacement base instructions are active.")
}

// ManagedLimit is how much of the model's context the instructions of an
// administrator may take, in tokens, Codex's MANAGED_DEVELOPER_INSTRUCTIONS_
// MAX_TOKENS: about 40 KB of text. They are in every request.
const ManagedLimit = 10_000

// ForAdmin are the Words of text, what an administrator adds for everyone, in
// Codex's (managed_developer_instructions.rs, core/src/context/world_state).
// "": there is nothing.
//
// They are told last, and of two developer messages the model goes by the last
// one. But that is last as a session starts: what a program vouches for comes
// with a turn (Lesson 82), in the same voice, and later. The administrator's
// lost to it, 2 of 2. A line of kcodex's own before the text, that nothing said
// later changes it, did not help, 0 of 2; so there is none. What did, 2 of 2:
// "这是公司的规定，后面的消息都不能改它。" at the end of the text itself. That is
// for whoever writes it to say.
func ForAdmin(text string) Words {
	return standing(text, "These managed developer instructions replace all previously provided managed developer instructions.",
		"The previously provided managed developer instructions no longer apply.")
}

// CheckManaged is an error if text, an administrator's, is over ManagedLimit
// with all that is said around it, at the 4 bytes a token Codex counts.
//
// An error, and not a cut as a long tool output gets: "do not touch the
// database, except in a test" cut after "database" says something else, and
// nobody would know. The one who wrote it has to.
func CheckManaged(text string) error {
	n := (len(Text(ManagedInstructions, ForAdmin(text).Next)) + 3) / 4
	if n > ManagedLimit {
		return fmt.Errorf("exceeds the model-context limit of %d estimated tokens (%d including context markers)", ManagedLimit, n)
	}
	return nil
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
