package worldstate

import (
	"cmp"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// Lesson 99: what the model has going when its conversation is made short. The
// calls that started it are gone with the rest, and it goes on; the summary has it
// if the model thought of it.

// Started is all of it, once, for the place where those calls were.
//
// Commands says which numbers there are, and how each is, and not what it is:
// that is in the call, so the model knows. Without the call it does not, and the
// number alone is of no use to it. gpt-6-luna had an import running as 1000 and
// a server as 1001, and had to start the server again: told the numbers, it
// looked for a process with ps, killed that, and started another with nohup, as
// it did when told nothing; that one goes with the rest of its group once the
// command is over (Lesson 50), and nothing serves the page. Or it read 1000
// first, to see what it was. That was 3 times of 3. Told which command each is, it
// went to the right one at once, 3 of 3. Asking does not help either: a poll
// gives what is new, and a server has nothing new to say.
//
// Codex tells the numbers alone, on purpose: its message is a developer's, and a
// command line is the model's, with anything in it that the model has read
// (command_sessions.rs). So this is told in nobody's voice, as the output of a tool
// that nobody called (Lesson 82), and once: what a command is does not change. How
// it is does, and that is for Commands.
type Started struct {
	Commands []StartedCommand // by ID
	Scripts  []StartedScript  // the oldest first
	Stored   []codemode.Stored
	// NoWait: the model has no wait to go on with the scripts. It may be another than
	// the one that started them (Lesson 98).
	NoWait bool
	// Before is what they were started before. Lesson 107.
	Before Before
}

// Before is what took the place of the conversation that Started and Had are about: they name it,
// for the model to know which one. Lesson 107.
type Before string

const (
	TheSummary Before = "" // nobody has to say so
	ThisWindow Before = "this window"
)

func (b Before) String() string { return cmp.Or(string(b), "the summary") }

// StartedCommand is a command the model can go on with, by write_stdin.
type StartedCommand struct {
	Command
	Line string
	Dir  string // "": where the model works
}

// StartedScript is a script of exec, which it can wait for.
type StartedScript struct {
	Cell   int
	Source string
	Over   bool // and nobody has been told how it went
}

const (
	// maxLine is how much of a command, or of a script, is told, in characters: to
	// know it again by, not to run it again from.
	maxLine = 200
	// maxStored is how many keys of the scripts' store are, the longest values' first.
	maxStored = 20
)

// Text is what to tell of it, "" for nothing.
func (s Started) Text() string {
	if len(s.Commands)+len(s.Scripts)+len(s.Stored) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "What was started before %s, and is still there:\n", s.Before)
	left := max(0, len(s.Commands)-MaxCommands)
	for _, c := range s.Commands[left:] {
		fmt.Fprintf(&b, "session %d", c.ID)
		if c.Dir != "" {
			fmt.Fprintf(&b, " (in %s)", oneLine(c.Dir))
		}
		if c.Exited {
			b.WriteString(", exited, poll to collect")
		}
		fmt.Fprintf(&b, ": %s\n", oneLine(c.Line))
	}
	if left > 0 {
		fmt.Fprintf(&b, "%d more sessions, started before those\n", left)
	}
	if s.NoWait && len(s.Scripts) > 0 {
		b.WriteString("wait is unavailable with the current tool set.\n")
	}
	for _, c := range s.Scripts {
		fmt.Fprintf(&b, "script cell %d", c.Cell)
		if c.Over {
			b.WriteString(", over, wait to collect")
		}
		fmt.Fprintf(&b, ": %s\n", oneLine(c.Source))
	}
	if len(s.Stored) > 0 {
		fmt.Fprintf(&b, "stored by scripts, for load: %s\n", codemode.Sizes(s.Stored, maxStored))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// StartedGone is what to tell a model that was told Started, of a session that was
// resumed since, or forked: all of it was the other's, and stopped with that, or goes
// on where this one cannot reach it. gpt-6-luna took a server that had been left
// running the day before to be up, 10 times of 10 (Commands): so would it here, with
// the summary to say so too.
const StartedGone = "Nothing that was started before the summary is there any more for you to go on with: " +
	"this session was resumed, or forked, since. What it did is done; look at what is there before you start any of it again."

// StartedGone is that, for what was started before b. Lesson 107.
func (b Before) StartedGone() string {
	return strings.Replace(StartedGone, TheSummary.String(), b.String(), 1)
}

// oneLine is the start of s on one line. What the model wrote in several must not
// look like more lines of the list.
func oneLine(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if utf8.RuneCountInString(s) <= maxLine {
		return s
	}
	return string([]rune(s)[:maxLine]) + "…"
}
