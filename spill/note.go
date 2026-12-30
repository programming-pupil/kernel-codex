package spill

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
)

// Reader is how the model can read a saved output, in words that end a
// sentence: with which of the tools it has. "": it has none for it, and then
// nothing is saved.
type Reader string

// The readers there are.
const (
	ByShell    Reader = "search it with rg, or read a part of it with sed -n"
	ByReadFile Reader = "read_file searches it (find), or reads a part of it (offset, limit)"
)

// Part says which part of a saved output the model gets here, of a command that
// it reads bit by bit.
type Part struct {
	From, To int  // lines, from 1; 0: all that came so far
	More     bool // it still runs, and the file grows
	// Washed says that the model gets it washed (package wash), and the file has
	// it as it was written: another number of lines, and codes in them. Lesson 93.
	Washed bool
}

// Note is what the model is told of k, after what it gets of the output: where
// the rest is, how much that is, and how to read it. "" if there is no file.
//
// It goes last, where a tool says how it went, and names the way to read the
// file. The few times it was tried, gpt-6-luna found that from a path alone,
// with a shell and without; the words are there for a model that would not.
// Codex's for a hook's output, "Full hook output saved to: ", are in the same
// place.
func (k Kept) Note(p Part, how Reader) string {
	if k.Path == "" {
		return ""
	}
	holds := fmt.Sprintf("(%s, %s bytes) is in %s", lines(k.Lines), Thousands(k.Bytes), k.Path)
	if p.Washed {
		holds = "as it was written " + holds
	}
	switch {
	case !k.Whole():
		return fmt.Sprintf("Only the start of it %s, for %v: %s.", holds, k.Why, how)
	case p.From > 1:
		all := "all of it"
		if p.More {
			all = "all of it so far"
		}
		return fmt.Sprintf("This is from line %s to line %s; %s %s: %s.", Thousands(int64(p.From)), Thousands(int64(p.To)), all, holds, how)
	case p.More:
		return fmt.Sprintf("All of it so far %s, and what comes goes there: %s.", holds, how)
	}
	return fmt.Sprintf("All of it %s: %s.", holds, how)
}

func lines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return Thousands(int64(n)) + " lines"
}

// On writes on cut where the file is, or why there is none, or not all of it:
// for whoever watches.
func (k Kept) On(cut *codexapi.Cut) {
	cut.File = k.Path
	if k.Why != nil {
		cut.NotSaved = k.Why.Error()
	}
}

// After is text with note after it, on a line of its own.
func After(text, note string) string {
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text + "\n" + note
}

// NotAgain is what the model is told of an output that was read out of a saved
// one, and is too long itself.
const NotAgain = "Not saved again: this was read from a saved output, and that is still there. Read less of it at a time."

// Worth says whether outputs are saved for a model that keeps l of each: not
// if the note alone, and they are all about as long, would take a quarter of
// that.
func (f *Folder) Worth(l excerpt.Limit, how Reader) bool {
	if !f.saves() || how == "" {
		return false
	}
	k := Kept{Path: f.path(1000), Bytes: f.limits.Output, Lines: 1_000_000, Of: f.limits.Output}
	l = excerpt.Set(l)
	l.Limit /= 4
	return excerpt.Fits(k.Note(Part{From: 1_000_000, To: 1_000_000, More: true}, how), l)
}

// Thousands is n with commas: 48,000.
func Thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Said is what a Note says of its file.
type Said struct {
	Path  string
	Lines int
	Start bool // it has only the start of the output
	Grows bool // it had all that had come so far
}

// said reads a Note, whichever way it was put. What is between the path and the reader is
// that more comes, or why there is only the start.
var said = regexp.MustCompile(`(Only the start of it|[Aa]ll of it so far|[Aa]ll of it) (?:as it was written )?\(([\d,]+) lines?, [\d,]+ bytes\) is in (.+?/\d+\.txt)(?:, .+?)?: (?:` +
	regexp.QuoteMeta(string(ByShell)) + `|` + regexp.QuoteMeta(string(ByReadFile)) + `)\.`)

// Notes are the Notes in text, a tool's result, as it is in the history: there is no other
// record of which outputs the model knows a file of. A script may have printed one in the
// middle of what it says. Anybody can write a line like it; whether there is such a file,
// and whose it is, File knows. Lesson 100.
func Notes(text string) (all []Said) {
	for line := range strings.Lines(text) {
		if !strings.Contains(line, " bytes) is in ") { // most do not, and a history is long
			continue
		}
		for _, m := range said.FindAllStringSubmatch(line, -1) {
			s := Said{Path: m[3], Start: m[1] == "Only the start of it", Grows: strings.HasSuffix(m[1], "so far")}
			s.Lines, _ = strconv.Atoi(strings.ReplaceAll(m[2], ",", ""))
			all = append(all, s)
		}
	}
	return all
}
