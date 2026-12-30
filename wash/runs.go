package wash

import "io"

// runs writes lines out.
type runs struct {
	out io.Writer
}

// line takes a whole line, and its end.
func (r *runs) line(text []byte, end string) {
	r.piece(text)
	r.piece([]byte(end))
}

// piece writes b, which is not a line: a part of one.
func (r *runs) piece(b []byte) {
	if len(b) > 0 {
		_, _ = r.out.Write(b)
	}
}

// settle writes out what is held back.
func (*runs) settle() {}
