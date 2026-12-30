package codemode

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"io"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/wash"
)

// Lesson 72: a script that runs on may show a lot before anybody looks. Its
// start and its end are kept, as of a command's output (unifiedexec): what a
// script is up to is in the first lines, what came of it in the last.

// maxPictures is how many pictures are kept until they are taken.
const maxPictures = 20

// shown is what a script has shown since it was last taken: text up to
// limit bytes. Past that, half of them are its start, the others its end.
type shown struct {
	limit int
	log   io.Writer // gets all of the text, whatever is left out here. Lesson 92
	any   bool      // of it

	head    []piece // the start, once something was left out
	between []piece // the pictures of what was left out
	rest    []piece // all there is, or the end
	bytes   int     // of text in rest
	room    int     // for text in rest, once head is set
	omitted int     // bytes of text

	pictures, unkept int

	// washer is what the text goes through before it is kept, nil if through
	// nothing; log has it as the script showed it. given is the checksum of
	// what went in, and clean of what came out. Lesson 93.
	washer       *wash.Washer
	given, clean uint32
	colored      bool
}

// wash has the text washed (package wash). A script gets what a command wrote as
// it is, and mostly shows it as it is. s stays where it is from now on.
func (s *shown) wash() { s.washer = wash.New(toShown{s}) }

type toShown struct{ s *shown }

func (t toShown) Write(p []byte) (int, error) {
	t.s.keep(p)
	return len(p), nil
}

// piece is a picture, or text: what was shown up to the next picture, a line
// end between one text() and the next. Each on its own, a script that shows a
// million empty strings would show nothing, and take a hundred megabytes.
type piece struct {
	text    []byte
	picture string // its URL; "" for text
}

func (s *shown) text(t string) {
	n := len(s.rest)
	if n == 0 || s.rest[n-1].picture != "" {
		s.settled(true) // the text before was taken, and is over
	}
	if s.open(); len(s.rest) == n || len(s.rest[n].text) > 0 {
		s.put("\n")
	}
	if s.log != nil && s.any {
		_, _ = io.WriteString(s.log, "\n")
	}
	s.any = true
	s.more(t)
}

// more adds the rest of a text that comes in pieces. Lesson 74.
func (s *shown) more(t string) {
	s.open() // it may have been taken in between
	if s.log != nil {
		_, _ = io.WriteString(s.log, t)
	}
	s.put(t)
}

// open has a piece of text come last, for more of it.
func (s *shown) open() {
	if n := len(s.rest); n == 0 || s.rest[n-1].picture != "" {
		s.rest = append(s.rest, piece{})
	}
}

// put is where text goes: into what is kept, or first through the washer.
func (s *shown) put(t string) {
	if s.washer == nil {
		s.keep([]byte(t))
		return
	}
	b := []byte(t)
	s.given = crc32.Update(s.given, crc32.IEEETable, b)
	_, _ = s.washer.Write(b) // never fails
}

func (s *shown) keep(t []byte) {
	s.open()
	last := &s.rest[len(s.rest)-1]
	last.text = append(last.text, t...)
	s.bytes += len(t)
	s.clean = crc32.Update(s.clean, crc32.IEEETable, t)
	if s.bytes > 2*s.limit { // not each time: that would be a million times
		s.squeeze()
	}
}

// settled is before something else than text comes, or somebody looks: over says
// that the text is over, for a picture comes next, or the script has ended.
func (s *shown) settled(over bool) {
	switch {
	case s.washer == nil:
		return
	case over:
		s.washer.Close()
	default:
		s.washer.Flush()
	}
	s.colored = s.washer.Colored() || s.colored
	if over {
		s.wash()
	}
}

func (s *shown) picture(dataURL string) {
	s.settled(true)
	if s.pictures++; s.pictures > maxPictures {
		s.unkept++
		return
	}
	s.rest = append(s.rest, piece{picture: dataURL})
}

// squeeze brings the text back to limit bytes.
func (s *shown) squeeze() {
	if s.head == nil {
		if s.bytes <= s.limit {
			return
		}
		s.room = s.limit
		for left := s.limit / 2; left > 0 && len(s.rest) > 0; {
			p := &s.rest[0]
			n := cut(p.text, min(left, len(p.text)), -1)
			s.head = append(s.head, piece{bytes.Clone(p.text[:n]), p.picture})
			s.bytes, s.room = s.bytes-n, s.room-n
			if n < len(p.text) {
				p.text = p.text[n:]
				break
			}
			left -= n
			s.rest = s.rest[1:]
		}
	}
	for s.bytes > s.room {
		p := &s.rest[0]
		n := cut(p.text, min(s.bytes-s.room, len(p.text)), +1)
		s.bytes, s.omitted = s.bytes-n, s.omitted+n
		if n < len(p.text) {
			p.text = bytes.Clone(p.text[n:]) // and let go of what was before
			return
		}
		if p.picture != "" {
			s.between = append(s.between, *p)
		}
		s.rest = s.rest[1:]
	}
}

// cut is n, or the next place in that direction where no character of text
// is cut in two.
func cut(text []byte, n, step int) int {
	for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
		n += step
	}
	return n
}

// take puts what is there into out, and starts again with nothing. over says that
// the script has ended.
func (s *shown) take(out *Outcome, over bool) {
	s.settled(over)
	s.squeeze()
	all := s.rest
	if s.omitted > 0 {
		all = append(s.head, piece{text: fmt.Appendf(nil, "[… %d bytes left out …]", s.omitted)})
		all = append(append(all, s.between...), s.rest...)
	}
	for _, p := range all {
		if p.picture != "" {
			out.Shown = append(out.Shown, codexapi.ImagePart(p.picture))
		} else {
			out.Shown = append(out.Shown, codexapi.TextPart(string(p.text)))
		}
	}
	out.Omitted, out.Unkept = s.omitted, s.unkept
	out.Washed, out.Colored = s.given != s.clean && s.washer != nil, s.colored
	*s = shown{limit: s.limit, log: s.log, any: s.any, washer: s.washer}
}
