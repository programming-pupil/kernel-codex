package patch

import "strings"

// Stream reads a patch while the model is still writing it, a piece at a
// time, and says which files it is about as soon as that can be told: a
// person waiting for a long patch sees where it has got to. A piece may
// end anywhere, in the middle of a line, of a character.
//
// What it says is news, no more. The whole patch goes through Parse once
// it is there, and nothing is done to a file before that. So a Stream that
// meets a line it cannot read says nothing more, and gives no error: Parse
// will. Codex's StreamingPatchParser (apply-patch/src/streaming_parser.rs).
// Lesson 56.
//
// The zero value is ready to use.
type Stream struct {
	p    parser
	line string // the line being written, as far as it has come
	lost bool   // a line it cannot read, or the end of the patch, came
}

// Write takes the next piece and returns the files that piece began: a
// file is known once its header's line is whole. A path cut short is a
// path too, another one.
func (s *Stream) Write(piece string) []File {
	if s.lost {
		return nil
	}
	had := len(s.p.files)
	s.line += piece
	for !s.lost {
		line, rest, whole := strings.Cut(s.line, "\n")
		if !whole {
			break
		}
		s.line = rest
		s.p.n++
		line = strings.TrimSuffix(line, "\r")
		if s.p.n == 1 {
			s.lost = strings.TrimSpace(line) != beginPatch
			continue
		}
		s.lost = s.p.line(line) != nil // *** End Patch too
	}
	return s.p.files[had:]
}
