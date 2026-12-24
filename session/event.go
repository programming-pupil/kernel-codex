// Package session puts the engine behind two queues. Lesson 9 adds it: a
// client no longer calls engine.RunTurn and waits; it submits to the
// submission queue and reads the event queue, and the engine runs in a
// goroutine of its own. Codex does the same: Session runs its
// submission_loop on a task of its own, and a client holds only the two
// ends, tx_sub and rx_event (core/src/session/mod.rs, SessionIo). The
// protocol says so in its first line: a SQ (Submission Queue) / EQ (Event
// Queue) pattern (protocol/src/protocol.rs).
package session

import (
	"time"

	"github.com/programming-pupil/kernel-codex/engine"
)

// Event is one entry of the event queue. Codex's is the same pair (Event:
// id and msg).
type Event struct {
	// ID is the submission the event answers. The events of a turn carry
	// the id of the StartTurn that started it, which is the turn's id. ""
	// answers none: SessionConfigured, the first event, comes before any
	// submission (Codex: INITIAL_SUBMIT_ID).
	ID  string
	Msg Msg
}

// Msg is what an event says. Codex's EventMsg has 86 kinds; kcodex has
// ten so far.
type Msg interface{ isMsg() }

// SessionConfigured is the first event of every session: it is up, and
// this is what it runs with. Codex's ThreadManager refuses a thread whose
// first event is anything else (SessionConfiguredNotFirstEvent).
type SessionConfigured struct {
	Model string
	Tools []string
}

// TurnStarted: the turn with this event's ID has begun.
type TurnStarted struct{}

// TurnEvent is one of the engine's own events (RequestSent, ReplyReceived,
// ToolStarted, ToolDone), passed on as it is. The engine runs in the
// session's goroutine; what it reports reaches the client through the
// queue, no longer by a call into the client's code.
type TurnEvent struct{ engine.Event }

// TurnComplete: the turn is over, the last of its events. Err is why it
// failed, nil if it did not. Codex's TurnComplete carries the last message,
// and the error too when the turn failed.
type TurnComplete struct {
	Result engine.Result
	Err    error
}

// TurnAborted: the turn was stopped before it was over. It is the last
// of the turn's events, in place of TurnComplete: a turn ends with one or
// the other, never both, so a client tells "it failed" from "it was
// stopped" by the kind of event, not by guessing from an error. Codex's
// TurnAborted carries the reason too, with the turn's id and its times.
type TurnAborted struct {
	Reason AbortReason
}

// AbortReason says why a turn was stopped. Codex's TurnAbortReason has
// four (Interrupted, Replaced, ReviewEnded, BudgetLimited); kcodex has the
// first so far.
type AbortReason string

// Interrupted: the user stopped the turn. Codex spells it the same way.
const Interrupted AbortReason = "interrupted"

// ShutdownComplete is the last event of a session: after it the queue is
// closed, and NextEvent returns ErrClosed.
type ShutdownComplete struct{}

// TurnSuspended: the turn was stopped by Suspend, its books left open: it
// is the last of its events, in place of TurnComplete or TurnAborted, and
// it is not written to the file, which must read as if the turn were
// still running. A client tells from it that the turn is to go on later,
// in another session. Codex sends the turn no event at all: its caller
// hears from the suspension's reply; a kcodex client reads events
// (Lesson 40).
type TurnSuspended struct{}

// ShellStarted: a user shell command is about to run; ShellDone follows
// once it has. Codex reports the two as a turn item (CommandExecution,
// source UserShell) started and completed.
//
// Their event carries the id of the turn the command runs in: its own, or
// the one it runs beside (Lesson 52). Submission is the id of the
// RunUserShellCommand that asked for it, the same as the turn's for a
// command with a turn of its own. Codex's item has the turn's id too, and
// none of the submission's.
type ShellStarted struct {
	Command    string
	Submission string // Lesson 52
}

// ShellDone: the command is over. ExitCode is -1 if it did not exit on its
// own. Output is what it wrote, stdout and stderr in one, up to 1 MiB: the
// history keeps less, what the model's policy says (Lesson 52). A command
// that ran beside a turn may be over after the turn is: then ShellDone
// comes after the turn's last event.
type ShellDone struct {
	Command    string
	Submission string // Lesson 52
	ExitCode   int
	Duration   time.Duration
	Output     string
}

// Error: what a submission asked for was not done; Err says why. Codex's
// Error event carries a message.
type Error struct {
	Err error
}

// SettingsApplied: a change of settings is in force, for the turns that
// start from now on; Settings are all of them, not only the ones it
// changed. Its ID is the change's. A turn running keeps the settings it
// started with. Every client reads it, not only the one that asked: a
// settings screen in an editor shows the model the user picked in the
// terminal. Codex's ThreadSettingsApplied carries the whole snapshot the
// same way. Lesson 23.
type SettingsApplied struct {
	Settings Settings
}

func (SessionConfigured) isMsg() {}
func (TurnStarted) isMsg()       {}
func (TurnEvent) isMsg()         {}
func (TurnComplete) isMsg()      {}
func (TurnAborted) isMsg()       {}
func (ShutdownComplete) isMsg()  {}
func (TurnSuspended) isMsg()     {}
func (ShellStarted) isMsg()      {}
func (ShellDone) isMsg()         {}
func (Error) isMsg()             {}
func (SettingsApplied) isMsg()   {}
