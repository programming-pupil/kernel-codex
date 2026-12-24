package patch

import (
	"fmt"
	"strings"
	"unicode"
)

// ParseError says what is wrong with a patch's text. The words are
// Codex's (ParseError in apply-patch/src/parser.rs): the model reads them,
// and Codex's models have read them before.
type ParseError struct {
	Line int // 0: the patch as a whole
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Line == 0 {
		return "invalid patch: " + e.Msg
	}
	return fmt.Sprintf("invalid hunk at line %d, %s", e.Line, e.Msg)
}

const (
	beginPatch = "*** Begin Patch"
	endPatch   = "*** End Patch"
	addFile    = "*** Add File: "
	deleteFile = "*** Delete File: "
	updateFile = "*** Update File: "
	moveTo     = "*** Move to: "
	endOfFile  = "*** End of File"
)

// Parse reads a patch. It is as lenient as Codex's parser: spaces around
// the headers do not matter, nor does a heredoc's "<<'EOF'" and "EOF"
// around the whole, which some models write out of habit.
//
// It takes two things more, which the grammar Codex gives the model allows
// (core/assets/tools/apply_patch.lark) but Codex's parser refuses: several
// @@ lines one below the other, and a file that only gets a new name.
func Parse(text string) (*Patch, error) {
	lines, err := between(strings.Split(strings.TrimSpace(text), "\n"))
	if err != nil {
		return nil, err
	}
	p := parser{n: 1}
	for _, line := range lines {
		p.n++
		if err := p.line(strings.TrimSuffix(line, "\r")); err != nil {
			return nil, err
		}
	}
	p.n++ // *** End Patch
	if err := p.endFile(); err != nil {
		return nil, err
	}
	if len(p.files) == 0 {
		return nil, &ParseError{Msg: "it changes no files"}
	}
	return &Patch{Files: p.files}, nil
}

// between is the lines between *** Begin Patch and *** End Patch.
func between(lines []string) ([]string, error) {
	last := len(lines) - 1
	switch strings.TrimSpace(lines[0]) {
	case "<<EOF", "<<'EOF'", `<<"EOF"`:
		if last >= 3 && strings.HasSuffix(lines[last], "EOF") {
			lines, last = lines[1:last], last-2
		}
	}
	if strings.TrimSpace(lines[0]) != beginPatch {
		return nil, &ParseError{Msg: "The first line of the patch must be '" + beginPatch + "'"}
	}
	if last == 0 || strings.TrimSpace(lines[last]) != endPatch {
		return nil, &ParseError{Msg: "The last line of the patch must be '" + endPatch + "'"}
	}
	return lines[1:last], nil
}

// parser is the state between two lines: the files so far, the last one
// being the one the lines belong to.
type parser struct {
	n     int // the line being read
	files []File
	added strings.Builder // what an Add has of its file so far
}

func (p *parser) fail(format string, args ...any) error {
	return &ParseError{Line: p.n, Msg: fmt.Sprintf(format, args...)}
}

func (p *parser) line(line string) error {
	var f File // the file line belongs to, if it starts none
	if n := len(p.files); n > 0 {
		f = p.files[n-1]
	}
	header := strings.TrimSpace(line)
	if f.Action == Update { // here a space at the start is a context line's
		header = strings.TrimRightFunc(line, unicode.IsSpace)
	}
	if done, err := p.header(header); done || err != nil {
		return err
	}
	if f.Action == Update {
		return p.change(&p.files[len(p.files)-1], line)
	}
	if text, ok := strings.CutPrefix(line, "+"); ok && f.Action == Add {
		p.added.WriteString(text + "\n")
		return nil
	}
	return p.fail("'%s' is not a valid hunk header. Valid hunk headers: '%s{path}', '%s{path}', '%s{path}'",
		strings.TrimSpace(line), addFile, deleteFile, updateFile)
}

// header reads a line that starts a file, if line is one.
func (p *parser) header(line string) (bool, error) {
	for prefix, action := range map[string]Action{addFile: Add, deleteFile: Delete, updateFile: Update} {
		if path, ok := strings.CutPrefix(line, prefix); ok {
			if err := p.endFile(); err != nil {
				return true, err
			}
			p.files = append(p.files, File{Action: action, Path: path, Line: p.n})
			return true, nil
		}
	}
	return false, nil
}

// endFile checks the file the lines so far belong to, now that there are
// no more of them.
func (p *parser) endFile() error {
	if len(p.files) == 0 {
		return nil
	}
	f := &p.files[len(p.files)-1]
	if f.Action != Update {
		f.Content = p.added.String()
		p.added.Reset()
		return nil
	}
	if len(f.Chunks) == 0 && f.MoveTo == "" {
		return &ParseError{Line: f.Line, Msg: fmt.Sprintf("Update file hunk for path '%s' is empty", f.Path)}
	}
	if n := len(f.Chunks); n > 0 && len(f.Chunks[n-1].Lines) == 0 {
		return p.fail("Update hunk does not contain any lines")
	}
	return nil
}

// change reads a line of an Update.
func (p *parser) change(f *File, line string) error {
	marker := strings.TrimRightFunc(line, unicode.IsSpace)
	var c *Chunk // the chunk line belongs to
	if n := len(f.Chunks); n > 0 {
		c = &f.Chunks[n-1]
	}
	if to, ok := strings.CutPrefix(marker, moveTo); ok && c == nil && f.MoveTo == "" {
		f.MoveTo = to
		return nil
	}
	if under, ok := strings.CutPrefix(marker, "@@"); ok && (under == "" || under[0] == ' ') {
		if c == nil || len(c.Lines) > 0 { // else one more @@ of the same chunk
			f.Chunks = append(f.Chunks, Chunk{})
			c = &f.Chunks[len(f.Chunks)-1]
		}
		if under != "" {
			c.Under = append(c.Under, under[1:])
		}
		return nil
	}
	if c != nil && c.AtEnd {
		if marker == "" {
			return nil
		}
		return p.fail("Expected update hunk to start with a @@ context marker, got: '%s'", line)
	}
	if marker == endOfFile {
		if c == nil || len(c.Lines) == 0 {
			return p.fail("Update hunk does not contain any lines")
		}
		c.AtEnd = true
		return nil
	}
	l := Line{Op: ' ', Bare: true}
	if line != "" {
		if l = (Line{Op: line[0], Text: line[1:]}); !strings.ContainsRune(" +-", rune(l.Op)) {
			return p.fail("Unexpected line found in update hunk: '%s'. Every line should start with "+
				"' ' (context line), '+' (added line), or '-' (removed line)", line)
		}
	}
	if c == nil { // the first chunk needs no @@
		f.Chunks = append(f.Chunks, Chunk{})
		c = &f.Chunks[0]
	}
	c.Lines = append(c.Lines, l)
	return nil
}
