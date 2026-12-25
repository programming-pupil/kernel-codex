package lines

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestNext(t *testing.T) {
	long := strings.Repeat("x", 100_000) // longer than the buffer
	for _, c := range []struct {
		name, in string
		most     int
		want     []string
		err      error
	}{
		{"lines", "a\nbc\n\n", 10, []string{"a\n", "bc\n", "\n"}, io.EOF},
		{"the last was not ended", "a\n{\"half\":", 100, []string{"a\n"}, io.EOF},
		{"as long as it may be", "abc\nabcd\n", 4, []string{"abc\n"}, ErrTooLong},
		{"longer than the buffer", long + "\nb\n", 100_001, []string{long + "\n", "b\n"}, io.EOF},
		{"too long, and longer than the buffer", long + "\nb\n", 100_000, nil, ErrTooLong},
		{"too long, and never ended", long, 90_000, nil, ErrTooLong},
	} {
		for kind, in := range map[string]io.Reader{"": strings.NewReader(c.in), ", a byte at a time": iotest.OneByteReader(strings.NewReader(c.in))} {
			r := NewReader(in, c.most)
			var got []string
			for {
				line, err := r.Next()
				if err != nil {
					if !errors.Is(err, c.err) {
						t.Errorf("%s%s: %v, want %v", c.name, kind, err, c.err)
					}
					break
				}
				got = append(got, string(line))
			}
			if strings.Join(got, "|") != strings.Join(c.want, "|") {
				t.Errorf("%s%s: %.60q, want %.60q", c.name, kind, got, c.want)
			}
		}
	}
}

// endless is a line that never ends.
type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	e.read += len(p)
	return len(p), nil
}

// TestEndless: a line without an end is given up at the limit, not when
// the memory is full.
func TestEndless(t *testing.T) {
	in := &endless{}
	if _, err := NewReader(in, 1<<20).Next(); !errors.Is(err, ErrTooLong) {
		t.Fatal(err)
	}
	if in.read > 2<<20 {
		t.Errorf("read %d bytes of it, for a limit of %d", in.read, 1<<20)
	}
}
