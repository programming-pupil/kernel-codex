package unifiedexec

import (
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
)

// Capture keeps what a command writes, for a command run to its end, with
// no session to poll: one the user types (Lesson 52). It keeps as much of
// it as a session keeps of the model's between two polls, the first half
// of maxOutputBytes and the last half, whatever the command writes. Make
// it with NewCapture; it is one writer's.
//
// Codex keeps 1 MiB of such a command too (EXEC_OUTPUT_MAX_BYTES,
// core/src/exec.rs), but the first 1 MiB alone: the end, where a build
// says what failed, is what goes.
type Capture struct {
	kept *kept

	log    *spill.File // Lesson 92
	reader spill.Reader
}

// NewCapture returns an empty Capture.
func NewCapture() *Capture { return &Capture{kept: newKept(false)} }

// Wash has the model read the output washed (Command.Wash); the user, who may see
// it on a screen, gets it as it came. Call it before the first Write. Lesson 93.
func (c *Capture) Wash() { c.kept = newKept(true) }

// Write never fails.
func (c *Capture) Write(p []byte) (int, error) {
	_, _ = c.log.Write(p) // never fails
	return c.kept.Write(p)
}

// Save has all that is written go to log too, for the model to look up what Cut
// leaves out, the way how says. Call it before the first Write, and Done once
// nobody calls Cut any more. Lesson 92.
func (c *Capture) Save(log *spill.File, how spill.Reader) { c.log, c.reader = log, how }

// Done lets go of the file, if Cut told nobody of it.
func (c *Capture) Done() { c.log.Drop() }

// String is what was kept, as it came, with a marker where bytes were dropped.
func (c *Capture) String() string { return c.kept.raw.text() }

// Cut is what the model reads, once nothing more comes: before, a line about the
// command, then the output, the two cut together to what policy, the model's,
// keeps of a tool's output, 10,000 tokens if it is not set. The words are those of
// Output.Text. Codex: format_exec_output_str (core/src/tools/mod.rs).
func (c *Capture) Cut(before string, policy excerpt.Limit) string {
	p := c.kept.now(true)
	l := excerpt.Set(policy)
	s, _ := said(before+p.text(), p.omitted, p.tokens(before), l, l, "", p.color, func(*codexapi.Cut) string {
		if c.log == nil {
			return ""
		}
		c.log.Close()
		return c.log.Keep().Note(spill.Part{Washed: p.changed()}, c.reader)
	})
	return s
}
