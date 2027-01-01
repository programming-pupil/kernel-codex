package fragment

import (
	"fmt"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/models"
)

// Aborted goes into the history once a turn the user stopped is over, after
// all the turn wrote: in the next turn the model reads that the user stopped
// it on purpose, and that what it ran may be half done. It is a user
// message, for it says what the user did. Codex's format and words
// (core/src/context/turn_aborted.rs), but for what running and scripts add.
// Lesson 11.
//
// running: a command the model started still runs, since stopping a turn
// does not stop them (Lesson 50). Codex always says that some may; kcodex
// says it only when one does: a model told of commands that are not there
// may go looking for them.
//
// scripts are those that ran on when the user stopped the turn, and were
// stopped with it: the model thinks that they run (Lesson 72). Codex does
// not say that they do not.
func Aborted(running bool, scripts []int) codexapi.Item {
	said := []string{"The user interrupted the previous turn on purpose."}
	if running {
		said = append(said, "Any running unified exec processes may still be running in the background.")
	}
	if len(scripts) > 0 {
		ids := strings.Trim(strings.ReplaceAll(fmt.Sprint(scripts), " ", ", "), "[]")
		said = append(said, "Scripts that were running were stopped as well: wait says how far each got (cell IDs: "+ids+").")
	}
	said = append(said, "If any tools/commands were aborted, they may have partially executed.")
	return New(TurnAborted, "\n"+strings.Join(said, " ")+"\n")
}

// ContentFilterGuidance is what the model is told when a content filter
// stops its answer, unless its catalog entry has other words for it
// (FilterWords): Codex's own (CONTENT_FILTER_GUIDANCE in prompts/src/
// model_messages.rs). Lesson 36.
const ContentFilterGuidance = "Your previous response was blocked by a content filter. " +
	"Do not treat this as a transient failure or try to reproduce or work around the blocked content " +
	"through repeated attempts, altered formatting, splitting, encoding, tools, subagents, or later wakes. " +
	"Briefly explain the limitation and offer a permitted alternative. Continue unrelated authorized work."

// Filtered is the message that tells it.
func Filtered() codexapi.Item { return FilteredSaying(ContentFilterGuidance) }

// FilteredSaying is Filtered in other words: those of FilterWords.
func FilteredSaying(words string) codexapi.Item { return New(ContentFilter, "\n"+words+"\n") }

// maxFilterGuidance is how many bytes an entry's words may take: they go
// into the history each time a filter stops an answer, and stay. Codex's
// number (MAX_CONTENT_FILTER_GUIDANCE_BYTES).
const maxFilterGuidance = 512

// FilterWords are what the model m is told of a filter: its entry's words,
// if it has any that can be used, else ContentFilterGuidance; the error says
// why the entry's are not used. Lesson 79.
func FilterWords(m models.Info) (models.Words, error) {
	return models.Rule{Max: maxFilterGuidance}.Choose(Of(ContentFilter).Key, m.ModelMessages.ContentFilterGuidance, ContentFilterGuidance)
}

// ShellCommand is what a command the user ran without the model leaves in
// the history: Codex's format, word for word (core/src/context/
// user_shell_command.rs), the marks and the body run together. A user
// message: the user ran it. Lesson 52.
func ShellCommand(command string, exitCode int, took time.Duration, output string) codexapi.Item {
	return New(UserShell, fmt.Sprintf("\n<command>\n%s\n</command>\n<result>\nExit code: %d\nDuration: %.4f seconds\nOutput:\n%s\n</result>\n",
		command, exitCode, took.Seconds(), output))
}

// ShellParts is what ShellCommand said, taken apart again: the command, which is the user's,
// and how it went, which nobody knows whose words are in. Lesson 114.
func ShellParts(text string) (command, printed string) {
	body, _ := Body(UserShell, text)
	command, printed, _ = strings.Cut(body, "\n</command>\n")
	return strings.TrimPrefix(command, "\n<command>\n"), printed
}

// NoTime is what the model is told, once, of a clock that cannot be read.
// Codex's words (core/src/context/current_time_reminder.rs). Lesson 68.
const NoTime = "failed to read current time"
