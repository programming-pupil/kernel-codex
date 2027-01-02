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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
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

// tokens is about how many tokens all that was written is, after before. What
// was dropped is taken to be like what was kept.
func (b *headTail) tokens(before string) int {
	n := excerpt.Tokens(before + string(b.head) + string(b.tail))
	if b.omitted == 0 {
		return n
	}
	kept := len(b.head) + len(b.tail)
	return int((int64(n)*int64(b.total()) + int64(kept) - 1) / int64(kept))
}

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

// DefaultMaxOutputTokens is how many tokens of output the model reads
// when nobody says: not it, in the call (max_output_tokens), nor its catalog
// entry.
const DefaultMaxOutputTokens = excerpt.Default

// render is the output as the model reads it, cut to l. text is what was
// kept, omitted how many bytes headTail dropped from it, originalTokens
// the guess for all of it. Output that was cut starts with a warning that
// says so (excerpt.Warned); where headTail had dropped some of it already,
// that says how much, in the place of how many lines there were, which nobody
// counted. Codex: CapturedStream's render (core/src/unified_exec/output.rs).
//
// The Cut says how much of it the model gets.
func render(text string, omitted int, l excerpt.Limit, originalTokens int) (string, codexapi.Cut) {
	if omitted == 0 {
		return excerpt.Warned(text, l)
	}
	truncated := excerpt.Middle(text, l)
	marker := omissionMarker(omitted)
	notice := ""
	if !strings.Contains(truncated, marker) { // the cut took the marker with it
		notice = marker + "\n"
	}
	cut := codexapi.Cut{Of: originalTokens, Read: excerpt.Tokens(truncated)}
	if excerpt.Fits(text, l) {
		return notice + truncated, cut
	}
	return excerpt.Warning(originalTokens) + notice + "\n" + truncated, cut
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
	// last read, the bytes headTail dropped included: for what is to be seen of
	// it, if it is washed. The number is there for the model to see how much of
	// it is missing here.
	OriginalTokens int

	// Reader is how whoever reads the answer can look up what is left out of
	// it: "", not at all, and then nothing is saved. Lesson 92.
	Reader spill.Reader

	text    string // what was kept of it, washed, marked where bytes were dropped
	omitted int
	color   string    // what the model is to know of its colors (Lesson 93)
	held    string    // what a cage kept it from, for the model (Lesson 120)
	raw     *headTail // what was kept of it as it came; nil: that is text
	screen  *drawn    // what is on the screen, if it is filled; that is not in text. Lesson 94

	log       *spill.File // all the command wrote, if it is saved
	lines     spill.Part  // which lines of that text is
	fromSaved bool        // it was read out of a saved output
	gone      func() bool // whether a command that runs on has left the table
}

// Done says that all that is wanted of the answer was read: what was saved goes,
// if nobody was told of it, and there is no other answer to come: the command
// is over, or was stopped since. Lesson 92.
func (o Output) Done() {
	if o.SessionID == 0 || o.gone != nil && o.gone() {
		o.log.Drop()
	}
}

// saved makes sure that all the command wrote is in a file, and is the note
// that says so; "" if it is not. cut gets where the file is, or why there is
// none. Lesson 92.
func (o Output) saved(cut *codexapi.Cut) string {
	switch {
	case o.Reader == "":
		return ""
	case o.fromSaved:
		return spill.NotAgain
	case o.log == nil:
		return ""
	}
	k := o.log.Keep()
	k.On(cut)
	return k.Note(o.lines, o.Reader)
}

// Data is the answer for a script (Lesson 70): what Text says in its
// header is in fields, and the output is whole, as far as it was kept, or
// maxTokens tokens of it if the script asks for that many. Nothing is saved
// by cutting it: a script takes what it needs of it, and the model reads
// only that. Codex: code_mode_result (core/src/tools/context.rs).
//
// Nor is it washed: a script counts lines, or looks for a color, and knows what
// it does. What it shows the model is (codemode). Lesson 93.
func (o Output) Data(maxTokens *int) Data {
	text, omitted := o.text, o.omitted
	if o.raw != nil {
		text, omitted = o.raw.text(), o.raw.omitted
	}
	d := Data{Output: text, SessionID: o.SessionID, WallTimeSeconds: o.Wall.Seconds()}
	if o.SessionID == 0 {
		d.ExitCode = &o.ExitCode
	}
	if omitted > 0 { // Lesson 92: the script can have the file read, too
		o.lines.Washed = false
		if note := o.saved(&codexapi.Cut{}); note != "" {
			marker := omissionMarker(omitted)
			d.Output = strings.Replace(text, marker, marker+" "+note, 1)
		}
	}
	if maxTokens != nil {
		d.Output = excerpt.Middle(d.Output, excerpt.InTokens(int64(*maxTokens)))
	}
	if o.held != "" { // there is no other place for it, and a script shows what went wrong as it is
		d.Output = spill.After(d.Output, o.held)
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
// The history cuts what is longer than 1.2 times the model's policy (Lesson
// 91), and this never is: the header is short. Codex's is long at times, and
// Codex cuts once more here, header included, so that the history need not.
func (o Output) Text(maxTokens int, model excerpt.Limit) string {
	s, _ := o.Read(maxTokens, model)
	return s
}

// Read is Text, and how much of the output is in it.
func (o Output) Read(maxTokens int, model excerpt.Limit) (string, codexapi.Cut) {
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
	const output = "Output:\n"
	l := excerpt.Least(maxTokens, model)
	var page string // what is on the screen is not cut for l: half of it is of no use
	if o.screen != nil {
		page = o.screen.text(excerpt.Room(model, model, h.String(), countRoom))
		l = excerpt.Room(l, model, h.String(), countRoom, page)
	}
	fmt.Fprintf(&h, "Original token count: %d\n"+output, o.OriginalTokens+excerpt.Tokens(page))
	s, cut := said(o.text, o.omitted, o.OriginalTokens, l, model, h.String()+page, notes(o.color, o.held), o.saved)
	switch {
	case page == "":
	case s == "":
		s = page
	default:
		s = spill.After(s, page)
	}
	return h.String() + s, cut
}

// notes are those of them that say something, a line each.
func notes(all ...string) string {
	return strings.Join(slices.DeleteFunc(all, func(s string) bool { return s == "" }), "\n")
}

// countRoom is as long as what Read says of how much output there was.
const countRoom = "Original token count: 1000000000\nOutput:\n\n"

// said is text as the model gets it, cut to l, and below it what kcodex has to
// say of it: color, of its colors, or of what a cage kept it from, and, if it was cut, what saved says, where all
// of it is. omitted and tokens are render's, around is what else the answer has,
// and policy the model's: all of that goes through the gate in one piece.
func said(text string, omitted, tokens int, l, policy excerpt.Limit, around, color string, saved func(*codexapi.Cut) string) (string, codexapi.Cut) {
	s, cut := render(text, omitted, l, tokens)
	if cut.Of == 0 {
		if color != "" { // there is room for it: a fifth more than l
			s = spill.After(s, color)
		}
		return s, cut
	}
	var where codexapi.Cut
	if notes := strings.TrimPrefix(color+"\n"+saved(&where), "\n"); strings.TrimSpace(notes) != "" {
		notes = strings.TrimSuffix(notes, "\n")
		s, cut = render(text, omitted, excerpt.Room(l, policy, around, warningRoom, notes), tokens)
		s = spill.After(s, notes)
	}
	cut.File, cut.NotSaved = where.File, where.NotSaved
	return s, cut
}

// warningRoom is as long as the warnings render puts before what it cut.
var warningRoom = excerpt.Warning(1<<40) + "Total output lines: 1000000000\n\n" + omissionMarker(1<<40)
