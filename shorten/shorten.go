// Package shorten says what becomes of the results of tools once a conversation has gone
// on from them, and when.
//
// A file that was read, a test that was run: each stays in the conversation, and each
// request has all of it once more. After twenty requests that is most of what is sent, and
// next to none of it is looked at again. So an old result gives way to a few lines and the
// path of a file that has all of it (Text).
//
// That is not free. The server has the conversation in its cache as it was sent, and reads
// it from there for a tenth of the price, or a twentieth. From the first result that is
// another, it finds nothing, and all that comes after is paid in full. Done as soon as a
// result is old, before each request, it costs more than it saves. So it is done seldom,
// and then to all that is old (Plan). Lesson 101.
//
// Codex cuts a result once, as it comes in, and has nothing of the kind: its issues 14206,
// 36101 and 65920, among others, ask for it.
package shorten

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/spill"
)

// The most of a result that stays of what it says went wrong: so many lines, of so many
// bytes.
const (
	MostLines = 10
	MostLine  = 200
)

// The words around what stays. begins starts what kcodex says of a result, and says to
// kcodex that it is short already.
const (
	begins      = "[kcodex: an older result, moved out of the conversation to save room. "
	beginsPart  = "[kcodex: an older result, of which you had a part, moved out of the conversation to save room. "
	beginsImage = "[kcodex: an older picture, moved out of the conversation to save room. It is in "
	ends        = " To run the command again shows how things are now, which may be something else.]"
	endsCall    = " To call it again shows how things are now, which may be something else.]" // of any other tool
	endsImage   = ": view_image shows it, as the file is now.]"
)

// Text is what stays of text, what a tool returned: how it went, the lines that say that
// something went wrong, and note, which says where all of it is (spill.Kept.Note). part says
// that text was not all of it to begin with.
//
// The lines are not there to spare a look into the file. Without them, nobody looks. Asked
// later which order in the log had not been paid, gpt-6-luna, told only where all of it was,
// read the log again, 3 times of 3; that had moved on by then, and it named another order,
// or none. That what was said then is only in the file, was told and did not help. With the
// line that said FAILED before its eyes, it had the order right.
func Text(text, note string, part bool) string {
	head, body := parts(text)
	var kept, notes []string
	n := 0
	for line := range strings.Lines(body) {
		line = strings.TrimRight(line, "\r\n")
		if len(spill.Notes(line)) > 0 { // another output that is in a file: this is all that says so
			notes = append(notes, line)
			continue
		}
		if !wrong(line) || strings.HasPrefix(line, excerpt.Warns) {
			continue
		}
		if n++; n <= MostLines {
			kept = append(kept, cut(line))
		}
	}
	var b strings.Builder
	b.WriteString(head)
	if n > 0 {
		b.WriteString("Lines of it that speak of something wrong")
		if n > MostLines {
			fmt.Fprintf(&b, ", the first %d of %d", MostLines, n)
		}
		b.WriteString(":\n" + strings.Join(kept, "\n") + "\n")
	}
	for _, s := range notes {
		if s != note {
			b.WriteString(s + "\n")
		}
	}
	first, last := begins, ends
	if part {
		first = beginsPart
	}
	if head == "" {
		last = endsCall
	}
	b.WriteString(first + note + last)
	return b.String()
}

// Picture is what stays of a picture that is in the file at path.
func Picture(path string) string { return beginsImage + path + endsImage }

// Done says whether text is what Text or Picture left.
func Done(text string) bool {
	return Aged(text) || strings.HasPrefix(last(text), beginsPart) || strings.HasPrefix(last(text), beginsImage)
}

// Aged says whether text is what Text left of a result that the model had all of.
func Aged(text string) bool { return strings.HasPrefix(last(text), begins) }

func last(text string) string { return text[strings.LastIndexByte(text, '\n')+1:] }

// PictureIn is the path in text that Picture wrote; "": it did not.
func PictureIn(text string) string {
	_, s, _ := strings.Cut(text, beginsImage)
	path, _, ok := strings.Cut(s, endsImage)
	if !ok {
		return ""
	}
	return path
}

// output is where what a command or a script has written begins; before it is how it went:
// whether it is over, with which exit code, and if not, the number to ask for it by.
const output = "Output:\n"

// parts are how the tool says it went, and the rest. Most tools say nothing of that.
func parts(text string) (head, body string) {
	for _, first := range []string{"Chunk ID: ", "Wall time", "Script "} {
		if strings.HasPrefix(text, first) {
			if i := strings.Index(text, output); i >= 0 {
				return text[:i+len(output)], text[i+len(output):]
			}
		}
	}
	return "", text
}

// Body is text without how it went: what goes into the file.
func Body(text string) string {
	_, body := parts(text)
	return body
}

func cut(line string) string {
	if len(line) <= MostLine {
		return line
	}
	return strings.ToValidUTF8(line[:MostLine], "") + "…"
}
