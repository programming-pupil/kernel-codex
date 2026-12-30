package wash

import (
	"bytes"
	"fmt"
	"hash/maphash"
	"io"
	"strings"
)

const (
	// most is how many lines may come again together: an error and the calls
	// that led to it.
	most = 20
	// A block of lines is written once only if it came so many times in a row,
	// and that is so many lines. In 19,193 files of source code (Go's, Codex's)
	// there are 5 where it does, all of them written by a program: what a model
	// reads to change it is as good as never touched. What it saves of shorter
	// ones is not worth the doubt.
	fewestTimes = 3
	fewestLines = 50
)

// runs writes lines, and of a line that comes again and again, or a few that do
// so together, it writes them once, and then how many times they came. Nothing
// is lost by it: the count is exact, and the lines are the same to the byte. A
// line that differs in one digit, the time or a number, is another line.
type runs struct {
	out   io.Writer
	last  []line // the last lines written out, 2*most at most
	p     int    // the last p of them come again now; 0: no
	n     int    // how many lines of that came, which are not written out
	spare [][]byte
}

type line struct {
	text []byte // with its end
	hash uint64
}

var seed = maphash.MakeSeed()

func (l line) same(m line) bool { return l.hash == m.hash && bytes.Equal(l.text, m.text) }

// line takes a whole line, and its end.
func (r *runs) line(text []byte, end string) {
	if len(text) > long {
		r.piece(text)
		r.piece([]byte(end))
		return
	}
	b := append(append(r.room(), text...), end...)
	l := line{b, maphash.Bytes(seed, b)}
	if r.p > 0 {
		if l.same(r.last[len(r.last)-r.p+r.n%r.p]) {
			r.n++
			r.spare = append(r.spare, b)
			return
		}
		r.end()
	}
	if r.p = r.again(l); r.p > 0 {
		r.n = 1
		r.spare = append(r.spare, b)
		return
	}
	r.write(l)
}

// room is memory for a line.
func (r *runs) room() []byte {
	n := len(r.spare)
	if n == 0 {
		return nil
	}
	b := r.spare[n-1][:0]
	r.spare = r.spare[:n-1]
	return b
}

// again is how many of the last lines come again now, l the first of them; 0 if
// they do not. If it may be several, the one that would have been right for the
// longest time: of a block with the same line in it twice, the block.
func (r *runs) again(l line) int {
	best, longest := 0, 0
	n := len(r.last)
	for p := 1; p <= min(most, n); p++ {
		if !l.same(r.last[n-p]) {
			continue
		}
		k := 1
		for n-p-k >= 0 && r.last[n-k].same(r.last[n-p-k]) {
			k++
		}
		if k > longest {
			best, longest = p, k
		}
	}
	return best
}

// end writes out the lines that came again: how many times, if it was often, and
// what came of the block since the last whole one.
func (r *runs) end() {
	if r.p == 0 {
		return
	}
	p, n, size := r.p, r.n, 0
	r.p, r.n = 0, 0
	block := r.last[len(r.last)-p:]
	for _, l := range block {
		size += len(l.text)
	}
	times := 1 + n/p
	note := Note(p, times)
	if times < fewestTimes || times*p < fewestLines || (times-1)*size <= len(note) {
		for range n { // the line p back is the next one, each time
			l := r.last[len(r.last)-p]
			r.write(line{append(r.room(), l.text...), l.hash})
		}
		return
	}
	_, _ = io.WriteString(r.out, note)
	// What comes now may be compared with what stands below the note only: the
	// model takes "the 2 lines above" for the two lines above.
	k := n % p
	for _, l := range block[:k] {
		_, _ = r.out.Write(l.text)
	}
	r.last = append(r.last[:0], block[:k]...)
}

func (r *runs) write(l line) {
	_, _ = r.out.Write(l.text)
	if len(r.last) == 2*most {
		r.spare = append(r.spare, r.last[0].text)
		r.last = append(r.last[:0], r.last[1:]...)
	}
	r.last = append(r.last, l)
}

// piece writes b, which is not a line: a part of one.
func (r *runs) piece(b []byte) {
	if len(b) > 0 {
		r.settle()
		_, _ = r.out.Write(b)
	}
}

// settle writes out what is held back. Whoever reads it now does not see what
// was before when they read on: what comes next starts anew.
func (r *runs) settle() {
	r.end()
	for _, l := range r.last {
		r.spare = append(r.spare, l.text)
	}
	r.last = r.last[:0]
}

// Note is what stands after a block of so many lines that came so many times.
//
// It says whose words it is. Without that, gpt-6-luna took it for a line of the
// file it was to change, and put it into its patch, both times it was tried; with
// it, in four patches, not once. The number is that of all, for the model has them to add
// up, and not to add one to.
func Note(lines, times int) string {
	if lines == 1 {
		return fmt.Sprintf("[kcodex: the line above is there %d times in a row, shown once]\n", times)
	}
	return fmt.Sprintf("[kcodex: the %d lines above are there %d times in a row, shown once]\n", lines, times)
}

// IsNote says whether line, without its end, is one Note wrote: in a patch, it is
// taken from what the model read, not from the file.
func IsNote(line string) bool {
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "[kcodex: the ") && strings.HasSuffix(line, " times in a row, shown once]")
}
