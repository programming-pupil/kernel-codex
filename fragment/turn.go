package fragment

import (
	"fmt"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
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
// stops its answer: Codex's words (CONTENT_FILTER_GUIDANCE in prompts/src/
// model_messages.rs). In Codex a model's catalog entry may give its own
// (model_messages.content_filter_guidance, up to 512 bytes); kcodex's
// catalog does not. Lesson 36.
const ContentFilterGuidance = "Your previous response was blocked by a content filter. " +
	"Do not treat this as a transient failure or try to reproduce or work around the blocked content " +
	"through repeated attempts, altered formatting, splitting, encoding, tools, subagents, or later wakes. " +
	"Briefly explain the limitation and offer a permitted alternative. Continue unrelated authorized work."

// Filtered is the message that tells it.
func Filtered() codexapi.Item { return New(ContentFilter, "\n"+ContentFilterGuidance+"\n") }

// ShellCommand is what a command the user ran without the model leaves in
// the history: Codex's format, word for word (core/src/context/
// user_shell_command.rs), the marks and the body run together. A user
// message: the user ran it. Lesson 52.
func ShellCommand(command string, exitCode int, took time.Duration, output string) codexapi.Item {
	return New(UserShell, fmt.Sprintf("\n<command>\n%s\n</command>\n<result>\nExit code: %d\nDuration: %.4f seconds\nOutput:\n%s\n</result>\n",
		command, exitCode, took.Seconds(), output))
}

// NoTime is what the model is told, once, of a clock that cannot be read.
// Codex's words (core/src/context/current_time_reminder.rs). Lesson 68.
const NoTime = "failed to read current time"
