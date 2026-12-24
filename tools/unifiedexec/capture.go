package unifiedexec

import "github.com/programming-pupil/kernel-codex/models"

// Capture keeps what a command writes, for a command run to its end, with
// no session to poll: one the user types (Lesson 52). It keeps as much of
// it as a session keeps of the model's between two polls, the first half
// of maxOutputBytes and the last half, whatever the command writes. Make
// it with NewCapture; it is one writer's.
//
// Codex keeps 1 MiB of such a command too (EXEC_OUTPUT_MAX_BYTES,
// core/src/exec.rs), but the first 1 MiB alone: the end, where a build
// says what failed, is what goes.
type Capture struct{ kept *headTail }

// NewCapture returns an empty Capture.
func NewCapture() *Capture { return &Capture{kept: newHeadTail(maxOutputBytes)} }

// Write never fails.
func (c *Capture) Write(p []byte) (int, error) { return c.kept.Write(p) }

// String is what was kept, with a marker where bytes were dropped.
func (c *Capture) String() string { return c.kept.text() }

// Cut is what the model reads: before, a line about the command, then
// String, the two cut together to what policy, the model's, keeps of a
// tool's output, 10,000 tokens if it is not set. The words are those of
// Output.Text. Codex: format_exec_output_str (core/src/tools/mod.rs).
func (c *Capture) Cut(before string, policy models.TruncationPolicy) string {
	b := budget{tokens: true, limit: DefaultMaxOutputTokens}
	if policy.Limit > 0 {
		b = budget{tokens: policy.Mode == models.Tokens, limit: int(policy.Limit)}
	}
	return render(before+c.String(), c.kept.omitted, b, approxTokens(len(before)+c.kept.total()))
}
