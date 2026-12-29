package worldstate

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/fragment"
)

// Commands are the commands the model started that it may still have to do
// with: they run on, or exited with something nobody has read.
//
// The model knows of one from the answer to its call, and that says how it was
// then. A server that has crashed since, or went with the kcodex it ran under,
// is up as far as the model knows. gpt-6-luna was to change the title of a
// page, whose server it had started the day before; the server was gone.
// Nobody told it, and it ended "刷新就能看到", 10 times of 10. Told in these
// words, it looked for the server, or started it again, 5 times of 5 where the
// test had made up the history, and 2 of 5 where kcodex had, with the rules of
// the project in it and the tests to run first. So it is better told, and not
// sure to think of it.
//
// It is of use while they run, too. Codex answers a call that the user stopped
// with "aborted by user", and does not say that the command goes on: told no
// more than that, the model started the tests anew 3 times of 5, with the first
// run still going; told that 1000 was running, it went to read that, 5 of 5.
// (kcodex's answer says so itself, since Lesson 50.)
//
// Codex has it in command_sessions.rs (core/src/context/world_state), in
// v0.172 behind a feature that is off, command_sessions_world_state, and on
// since (PR 65746). The words are Codex's, without its "in use": a call on a
// session that another waits on waits its turn here.
type Commands struct {
	List []Command // by ID, in the order they were started
	// NoPoll: the model has no write_stdin to read their output with.
	NoPoll bool
	// Heard: a tool's answer speaks of a command that runs on. So the model may
	// take it to do so, though it was never told here.
	Heard bool
}

// Command is one of them. Its ID is all that says which: the command line is
// the model's, and may have in it what the model read somewhere; it is not
// repeated in a message that speaks as the program does.
type Command struct {
	ID     int
	Exited bool
}

// MaxCommands is how many are listed, those started last. Codex's
// MAX_SESSIONS.
const MaxCommands = 16

// Kind is their name (Section).
func (Commands) Kind() fragment.Kind { return fragment.CommandSessions }

// Say is the whole list, if it is not the one the model was told last: it is
// short, and says itself that it takes the place of the last one. That there
// are none is told only to a model that knows of some.
func (c Commands) Say(told []string) string {
	now := c.body()
	switch {
	case len(told) > 0 && told[len(told)-1] == now:
		return ""
	case len(told) == 0 && len(c.List) == 0 && !c.Heard:
		return ""
	}
	return now
}

func (c Commands) body() string {
	var b strings.Builder
	b.WriteString("\nCurrent command sessions for this thread (supersedes earlier snapshots). Exited sessions retain results for write_stdin.\n")
	if len(c.List) == 0 {
		b.WriteString("None.\n")
		return b.String()
	}
	if c.NoPoll {
		b.WriteString("write_stdin is unavailable with the current tool set.\n")
	}
	left := max(0, len(c.List)-MaxCommands)
	for _, s := range c.List[left:] {
		how := "running"
		if s.Exited {
			how = "exited; poll to collect"
		}
		fmt.Fprintf(&b, "%d: %s\n", s.ID, how)
	}
	if left > 0 {
		fmt.Fprintf(&b, "%d additional sessions omitted; this snapshot is incomplete.\n", left)
	}
	return b.String()
}
