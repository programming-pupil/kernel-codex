// Package unifiedexec runs the commands of exec_command and write_stdin.
// Lesson 50 starts it.
//
// A command the model runs may take a second or an hour. Waiting for it
// to finish holds up the whole turn; killing it after a time loses what
// it was doing. Here a command runs in a session of its own: exec_command
// waits a while (yield_time_ms) and returns what the command wrote so
// far; if the command is still running, it keeps running, and the answer
// says which session to poll for the rest (write_stdin, with nothing to
// write). The turn goes on in the meantime.
//
// Codex's counterpart is core/src/unified_exec. What it does with a
// pseudo-terminal, and writing to a command (tty, write_stdin's chars),
// comes in the next lesson.
package unifiedexec

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/models"
)

// maxOutputBytes is the most of a command's output kept between two
// reads of it: the first half of it and the last half; the bytes in the
// middle are dropped, and counted. A command that writes 1 GB between two
// polls costs 1 MiB. Codex: UNIFIED_EXEC_OUTPUT_MAX_BYTES, 1 MiB.
const maxOutputBytes = 1 << 20

// headTail keeps the first max/2 bytes written to it and the last max/2,
// and counts the bytes in between it dropped. It is Codex's
// HeadTailBuffer (utils/head-tail-buffer): the start of a command's
// output says what the command is doing, the end how it is doing now;
// the middle is what can go.
type headTail struct {
	max     int
	head    []byte
	tail    []byte
	omitted int
}

func newHeadTail(max int) *headTail { return &headTail{max: max} }

func (b *headTail) Write(p []byte) (int, error) {
	n := len(p)
	headBudget := b.max / 2
	if room := headBudget - len(b.head); room > 0 {
		k := min(room, len(p))
		b.head = append(b.head, p[:k]...)
		p = p[k:]
	}
	tailBudget := b.max - headBudget
	if len(p) >= tailBudget { // p alone fills the tail
		b.omitted += len(b.tail) + len(p) - tailBudget
		b.tail = append(b.tail[:0:0], p[len(p)-tailBudget:]...)
		return n, nil
	}
	b.tail = append(b.tail, p...)
	if over := len(b.tail) - tailBudget; over > 0 {
		b.omitted += over
		b.tail = b.tail[over:]
	}
	return n, nil
}

// total is how many bytes were written, the dropped ones included.
func (b *headTail) total() int { return len(b.head) + len(b.tail) + b.omitted }

// empty says whether nothing was written.
func (b *headTail) empty() bool { return b.total() == 0 }

// text is what was kept, as text, with a marker where bytes were
// dropped. A byte sequence that is not UTF-8, or that the cut split in
// two, reads as U+FFFD. Codex: to_bytes_with_omission_marker, then
// from_utf8_lossy.
func (b *headTail) text() string {
	var s strings.Builder
	s.Write(b.head)
	if b.omitted > 0 {
		s.WriteString("\n" + omissionMarker(b.omitted) + "\n")
	}
	s.Write(b.tail)
	return strings.ToValidUTF8(s.String(), "\uFFFD")
}

// omissionMarker stands where n bytes were dropped. Codex's words
// (format_output_omission_marker).
func omissionMarker(n int) string { return fmt.Sprintf("... %d bytes omitted ...", n) }

// The model reads at most so many tokens of a command's output. Tokens
// are not counted, but guessed from bytes, 4 to a token, as Codex guesses
// them (utils/string/src/truncate.rs): counting them would need the
// model's tokenizer, and what is cut needs no more than a guess.

const bytesPerToken = 4

// DefaultMaxOutputTokens is how many tokens of output the model reads
// when it does not say (max_output_tokens). Codex:
// DEFAULT_MAX_OUTPUT_TOKENS, 10000.
const DefaultMaxOutputTokens = 10_000

// approxTokens guesses how many tokens n bytes are, rounding up.
func approxTokens(n int) int { return (n + bytesPerToken - 1) / bytesPerToken }

// budget is how much output the model reads: limit tokens, or limit
// bytes. Codex: TruncationPolicy.
type budget struct {
	tokens bool
	limit  int
}

func (b budget) bytes() int {
	if b.tokens {
		return b.limit * bytesPerToken
	}
	return b.limit
}

// outputBudget is the smaller of the two: maxTokens tokens, what the
// call asks for, and what the model's policy keeps of a tool's output.
// A model asks for more than its policy in vain ("larger requests may be
// capped by policy", the description says). A policy not set caps
// nothing. Codex: model_output_policy (core/src/tools/context.rs).
func outputBudget(maxTokens int, model models.TruncationPolicy) budget {
	asked := budget{tokens: true, limit: maxTokens}
	if model.Limit <= 0 {
		return asked
	}
	policy := budget{tokens: model.Mode == models.Tokens, limit: int(model.Limit)}
	if asked.bytes() < policy.bytes() {
		return asked
	}
	return policy
}

// Budget is policy, or maxTokens tokens, whichever is less, for an answer
// that is no command's (Lesson 72: a script's).
func Budget(maxTokens int, policy models.TruncationPolicy) models.TruncationPolicy {
	b := outputBudget(maxTokens, policy)
	if b.tokens {
		return models.TruncationPolicy{Mode: models.Tokens, Limit: int64(b.limit)}
	}
	return models.TruncationPolicy{Mode: models.Bytes, Limit: int64(b.limit)}
}

// truncate cuts s to b, keeping its start and its end, half of b each,
// and puts a marker in the middle saying how much is gone: tokens, or
// chars for a budget in bytes. It cuts between runes only. Codex:
// truncate_text, with plan_token_truncation and truncate_middle_chars.
func truncate(s string, b budget) string {
	limit := b.bytes()
	if len(s) <= limit {
		return s
	}
	left := limit / 2
	right := limit - left
	if b.tokens {
		start := floorRune(s, left)
		end := ceilRune(s, len(s)-right)
		removed := approxTokens(len(s) - limit) // what is over the budget, not what was cut
		return s[:start] + fmt.Sprintf("…%d tokens truncated…", removed) + s[end:]
	}
	// Codex's split_string: the runes that end within left, the runes that
	// start at len-right or after, and the count of those in between.
	prefixEnd, suffixStart, removed := 0, len(s), 0
	suffixStarted := false
	for i, r := range s {
		end := i + utf8.RuneLen(r)
		switch {
		case end <= left:
			prefixEnd = end
		case i >= len(s)-right:
			if !suffixStarted {
				suffixStart, suffixStarted = i, true
			}
		default:
			removed++
		}
	}
	suffixStart = max(suffixStart, prefixEnd)
	return s[:prefixEnd] + fmt.Sprintf("…%d chars truncated…", removed) + s[suffixStart:]
}

// Truncate is s cut to policy's limit, if it is longer: its start and its
// end, and in the middle how much is gone. It is what a command's output
// is cut with, for a text of another kind. Codex's truncate_text
// (utils/output-truncation/src/lib.rs). Lesson 64.
func Truncate(s string, policy models.TruncationPolicy) string {
	return truncate(s, budget{tokens: policy.Mode == models.Tokens, limit: int(policy.Limit)})
}

// floorRune is the start of the rune at byte i of s, i itself if a rune
// starts there.
func floorRune(s string, i int) int {
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

// ceilRune is the start of the first rune at byte i of s or after it.
func ceilRune(s string, i int) int {
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

// lineCount counts the lines of s as Rust's str::lines does: a last line
// needs no newline, and a newline at the end starts no line.
func lineCount(s string) int {
	n := strings.Count(s, "\n")
	if s != "" && !strings.HasSuffix(s, "\n") {
		n++
	}
	return n
}

// render is the output as the model reads it, cut to b. text is what was
// kept, omitted how many bytes headTail dropped from it, originalTokens
// the guess for all of it. Output that was cut starts with a warning that
// says so; the model then knows it did not see everything, and can ask
// again for less (a grep, a tail). Codex: CapturedStream's render
// (core/src/unified_exec/output.rs) and formatted_truncate_text, the
// words theirs.
func render(text string, omitted int, b budget, originalTokens int) string {
	if omitted == 0 {
		if len(text) <= b.bytes() {
			return text
		}
		return fmt.Sprintf("Warning: truncated output (original token count: %d)\nTotal output lines: %d\n\n",
			approxTokens(len(text)), lineCount(text)) + truncate(text, b)
	}
	truncated := truncate(text, b)
	marker := omissionMarker(omitted)
	notice := ""
	if !strings.Contains(truncated, marker) { // the cut took the marker with it
		notice = marker + "\n"
	}
	if len(text) <= b.bytes() {
		return notice + truncated
	}
	return fmt.Sprintf("Warning: truncated output (original token count: %d)\n%s\n%s",
		originalTokens, notice, truncated)
}

// Output is what one exec_command or write_stdin call got of a command.
// Codex: ExecCommandToolOutput (core/src/tools/context.rs).
type Output struct {
	ChunkID string        // six hex digits, new for each answer
	Wall    time.Duration // how long the call waited
	// SessionID is the session to poll, if the command is still running;
	// 0 if it exited, and then ExitCode says how.
	SessionID int
	ExitCode  int
	// OriginalTokens is the guess for all the command wrote since it was
	// last read, the bytes headTail dropped included.
	OriginalTokens int

	text    string // what was kept of it, marked where bytes were dropped
	omitted int
}

// Data is the answer for a script (Lesson 70): what Text says in its
// header is in fields, and the output is whole, as far as it was kept, or
// maxTokens tokens of it if the script asks for that many. Nothing is saved
// by cutting it: a script takes what it needs of it, and the model reads
// only that. Codex: code_mode_result (core/src/tools/context.rs).
func (o Output) Data(maxTokens *int) Data {
	d := Data{Output: o.text, SessionID: o.SessionID, WallTimeSeconds: o.Wall.Seconds()}
	if o.SessionID == 0 {
		d.ExitCode = &o.ExitCode
	}
	if maxTokens != nil {
		d.Output = truncate(o.text, budget{tokens: true, limit: *maxTokens})
	}
	return d
}

// Data is an Output as a script gets it; DataSchema describes it.
type Data struct {
	Output          string  `json:"output"`
	ExitCode        *int    `json:"exit_code,omitempty"`  // nil: it is still running
	SessionID       int     `json:"session_id,omitempty"` // the session to poll then
	WallTimeSeconds float64 `json:"wall_time_seconds"`
}

// DataSchema is the JSON schema of Data.
const DataSchema = `{"type":"object","properties":{` +
	`"output":{"type":"string"},` +
	`"exit_code":{"type":"integer","description":"not there while the command runs"},` +
	`"session_id":{"type":"integer","description":"there while it runs: for write_stdin"},` +
	`"wall_time_seconds":{"type":"number"}` +
	`},"required":["output","wall_time_seconds"]}`

// runsOn is before the ID of a command that runs on. Codex's words.
const runsOn = "Process running with session ID "

// RunsOn is what an answer says of the command id that runs on.
func RunsOn(id int) string { return runsOn + strconv.Itoa(id) }

// SaysRunsOn says whether output, a tool's, speaks of a command that ran on
// when it was written. Lesson 83.
func SaysRunsOn(output string) bool { return strings.Contains(output, runsOn) }

// Text is the answer the model reads: a header, then the output, cut to
// maxTokens tokens or to what model, the model's policy, keeps of a
// tool's output, whichever is less. The format and the words are Codex's
// (response_header and response_text).
//
// Codex then cuts once more, to 1.2 times the model's policy, header
// included: that is the cut the history makes when it records a tool's
// output, done early so it never cuts twice. kcodex's history cuts
// nothing yet; that cut comes with the lesson on truncating output.
func (o Output) Text(maxTokens int, model models.TruncationPolicy) string {
	var h strings.Builder
	if o.ChunkID != "" {
		fmt.Fprintf(&h, "Chunk ID: %s\n", o.ChunkID)
	}
	fmt.Fprintf(&h, "Wall time: %.4f seconds\n", o.Wall.Seconds())
	if o.SessionID != 0 {
		h.WriteString(RunsOn(o.SessionID) + "\n")
	} else {
		fmt.Fprintf(&h, "Process exited with code %d\n", o.ExitCode)
	}
	fmt.Fprintf(&h, "Original token count: %d\n", o.OriginalTokens)
	h.WriteString("Output:\n")
	return h.String() + render(o.text, o.omitted, outputBudget(maxTokens, model), o.OriginalTokens)
}
