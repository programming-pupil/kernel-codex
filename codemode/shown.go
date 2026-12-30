package codemode

import (
	"bytes"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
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
}

// piece is a picture, or text: what was shown up to the next picture, a line
// end between one text() and the next. Each on its own, a script that shows a
// million empty strings would show nothing, and take a hundred megabytes.
type piece struct {
	text    []byte
	picture string // its URL; "" for text
}

func (s *shown) text(t string) {
	if n := len(s.rest); n == 0 || s.rest[n-1].picture != "" {
		s.rest = append(s.rest, piece{})
	} else {
		s.rest[n-1].text = append(s.rest[n-1].text, '\n')
		s.bytes++
	}
	if s.log != nil && s.any {
		_, _ = io.WriteString(s.log, "\n")
	}
	s.any = true
	s.more(t)
}

// more adds the rest of a text that comes in pieces. Lesson 74.
func (s *shown) more(t string) {
	if n := len(s.rest); n == 0 || s.rest[n-1].picture != "" {
		s.rest = append(s.rest, piece{}) // it was taken in between
	}
	if s.log != nil {
		_, _ = io.WriteString(s.log, t)
	}
	last := &s.rest[len(s.rest)-1]
	last.text = append(last.text, t...)
	s.bytes += len(t)
	if s.bytes > 2*s.limit { // not each time: that would be a million times
		s.squeeze()
	}
}

func (s *shown) picture(dataURL string) {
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

// take returns what is there, and starts again with nothing.
func (s *shown) take() (parts []codexapi.ContentPart, omitted, unkept int) {
	s.squeeze()
	all := s.rest
	if s.omitted > 0 {
		all = append(s.head, piece{text: fmt.Appendf(nil, "[… %d bytes left out …]", s.omitted)})
		all = append(append(all, s.between...), s.rest...)
	}
	for _, p := range all {
		if p.picture != "" {
			parts = append(parts, codexapi.ImagePart(p.picture))
		} else {
			parts = append(parts, codexapi.TextPart(string(p.text)))
		}
	}
	omitted, unkept = s.omitted, s.unkept
	*s = shown{limit: s.limit, log: s.log, any: s.any}
	return parts, omitted, unkept
}
