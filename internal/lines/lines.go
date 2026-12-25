// Package lines reads what another program sends, a line at a time, and no
// line longer than the reader has said.
package lines

import (
	"bufio"
	"errors"
	"io"
)

// ErrTooLong is a line longer than it may be. What comes after it is not
// worth reading: nobody knows where the next line starts.
var ErrTooLong = errors.New("a line longer than it may be")

// Reader reads lines from a program that is not trusted. A bufio.Scanner
// would do, but for one thing: it hands out the last line whether or not
// it was ended, and half a message can look like a whole one.
type Reader struct {
	r    *bufio.Reader
	most int
}

// NewReader is a Reader of r, for lines of at most most bytes, their end
// included.
func NewReader(r io.Reader, most int) *Reader {
	return &Reader{bufio.NewReaderSize(r, 1<<16), most}
}

// Next is the next line, with its end; it is good until the next call. A
// line that was not ended is none: whoever wrote it died over it. The error
// is io.EOF then, too, and if reading fails for any other reason. No more
// than most bytes are ever kept, however long the line is.
func (r *Reader) Next() ([]byte, error) {
	var line []byte
	for {
		part, err := r.r.ReadSlice('\n')
		if len(line)+len(part) > r.most {
			return nil, ErrTooLong
		}
		if err == nil && line == nil {
			return part, nil // whole, and not copied
		}
		line = append(line, part...)
		if err == nil {
			return line, nil
		} else if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, io.EOF
		}
	}
}
