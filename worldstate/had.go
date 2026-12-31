package worldstate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Lesson 100: what the model was given before its conversation was made short, and can
// have again.

// Had is where it is, once, for the place where it was: after Started, which is what goes
// on. That changes, and is over when the session is; a file on the disk is there for the
// next one too. So Started is asked of the program, and this is read from the
// conversation, the last Had among it (ReadHad).
//
// It says where, and not what is in it: the model has a tool to look with. gpt-6-luna,
// asked for one code out of 4,000 that a command had printed, read the listing, then the
// source, and said after 4 requests that it could not be found, "you can look in the
// output of that time": it was in a file, and nothing said so. With the path it searched
// that file, and had the code with 2. For a detail of a screenshot it was 3 requests, for
// it had to look for the file first, and 2.
type Had struct {
	Outputs  []HadOutput // saved whole (package spill), the oldest first
	Pictures []HadPicture
	// MoreOutputs and MorePictures are how many there were before those.
	MoreOutputs, MorePictures int
	// Tools are the ones that scripts called and that the model had to look for. They are
	// in no file, but it is the same question: what it has been told once already.
	Tools []HadTool
	// Before is what the model had it before. ReadHad does not say: it is told of anew by then.
	// Lesson 107.
	Before Before
}

// HadTool is how a script calls a tool: comments, and then the call, tools.Name(…, on a
// line of its own (tools.Doc).
type HadTool struct{ Name, Doc string }

// HadOutput is a saved output of which the model has read a part.
type HadOutput struct {
	Of    string // what printed it: Quoted a command, and others in words
	Path  string
	Lines int
	Start bool // the file has only the start of it
	Grows bool // it was not over when the model read of it
	// Aged says that it was not too long, and went into a file for being old (Lesson 101).
	// The model is not told that: what it says is that this one goes before the others, if
	// there are too many.
	Aged bool
}

// HadPicture is a picture in a file.
type HadPicture struct {
	By   string // "the user sent", "made by image_gen.imagegen"; "": the model looked at it
	Path string
}

// MostHad is how many outputs, and how many pictures, are told of: the last ones. Claude
// Code tells of five files.
const MostHad = 5

const (
	hadHead  = "What you had before %s, and where it still is:"
	hadTools = "tools you found, and called in scripts:"
)

// Text is what to tell of it, "" for nothing. The paths are quoted as Go does it, for a file
// may be called anything, and ReadHad reads them.
func (h Had) Text() string {
	var b strings.Builder
	if h.MoreOutputs > 0 {
		fmt.Fprintf(&b, "%s from before these, not listed\n", counted(h.MoreOutputs, "saved output"))
	}
	for _, o := range h.Outputs {
		part := "all " + counted(o.Lines, "line")
		if o.Start {
			part = "the first " + counted(o.Lines, "line")
		} else if o.Grows {
			part += " so far"
		}
		fmt.Fprintf(&b, "%s of %s: %q\n", part, o.Of, o.Path)
	}
	if h.MorePictures > 0 {
		fmt.Fprintf(&b, "%s from before these, not listed\n", counted(h.MorePictures, "picture"))
	}
	for _, p := range h.Pictures {
		by := ""
		if p.By != "" {
			by = " " + p.By
		}
		fmt.Fprintf(&b, "picture%s: %q\n", by, p.Path)
	}
	if len(h.Tools) > 0 {
		b.WriteString(hadTools + "\n")
	}
	for _, t := range h.Tools {
		b.WriteString(t.Doc + "\n")
	}
	if b.Len() == 0 {
		return ""
	}
	return fmt.Sprintf(hadHead, h.Before) + "\n" + strings.TrimSuffix(b.String(), "\n")
}

// counted is n of what: 4,002 lines, 1 line.
func counted(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s + " " + what
}

// Quoted is s, a command or a script, as a line of Had has it: on one line, its start.
func Quoted(s string) string { return strconv.Quote(oneLine(s)) }

var (
	hadOutput  = regexp.MustCompile(`^(all|the first) ([\d,]+) lines?( so far)? of (.+): ("(?:[^"\\]|\\.)*")$`)
	hadPicture = regexp.MustCompile(`^picture(?: (.+?))?: ("(?:[^"\\]|\\.)*")$`)
	hadCall    = regexp.MustCompile(`^tools\.([A-Za-z_$][\w$]*)\(`)
	hadMore    = regexp.MustCompile(`^([\d,]+) (saved output|picture)s? from before these, not listed$`)
)

// ReadHad is what text, a Had's, says. The next time the conversation is made short, what
// was told the last time is all there is of what was before that.
func ReadHad(text string) (h Had) {
	number := func(s string) int {
		n, _ := strconv.Atoi(strings.ReplaceAll(s, ",", ""))
		return n
	}
	text, docs, _ := strings.Cut(text, "\n"+hadTools+"\n")
	var doc []string
	for l := range strings.Lines(docs) {
		doc = append(doc, strings.TrimSuffix(l, "\n"))
		if m := hadCall.FindStringSubmatch(l); m != nil { // the others are comments
			h.Tools = append(h.Tools, HadTool{Name: m[1], Doc: strings.Join(doc, "\n")})
			doc = nil
		}
	}
	for l := range strings.Lines(text) {
		l = strings.TrimSuffix(l, "\n")
		if m := hadMore.FindStringSubmatch(l); m != nil {
			if m[2] == "picture" {
				h.MorePictures = number(m[1])
			} else {
				h.MoreOutputs = number(m[1])
			}
		} else if m := hadPicture.FindStringSubmatch(l); m != nil {
			path, _ := strconv.Unquote(m[2])
			h.Pictures = append(h.Pictures, HadPicture{By: m[1], Path: path})
		} else if m := hadOutput.FindStringSubmatch(l); m != nil {
			path, _ := strconv.Unquote(m[5])
			h.Outputs = append(h.Outputs, HadOutput{Of: m[4], Path: path, Lines: number(m[2]), Start: m[1] == "the first", Grows: m[3] != ""})
		}
	}
	return h
}
