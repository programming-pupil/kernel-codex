// Package diff says how one text became another, line by line, in the
// format of git diff. Lesson 57.
//
// Codex takes the diff from a library, similar; kcodex writes its own, a
// page of code: Myers's algorithm (An O(ND) Difference Algorithm and Its
// Variations, 1986), which git's diff is built on too.
package diff

import (
	"fmt"
	"slices"
	"strings"
)

// context is how many unchanged lines a hunk shows around a change, git's
// and Codex's number.
const context = 3

// maxEdits is how many lines apart two texts may be for same to look for
// the shortest way from one to the other in one go. The work grows with
// its square. Codex sets a time, 100 ms, after which similar settles for
// less: the same two texts may then give two diffs, on a fast machine and
// on a slow one. A count gives one.
const maxEdits = 1000

// block is n lines that are the same in both texts: from line a of the
// old, from line b of the new.
type block struct{ a, b, n int }

// split is s in lines, each with its newline; the last may have none.
func split(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if n := len(lines); lines[n-1] == "" { // after the last newline, or of no text at all
		lines = lines[:n-1]
	}
	return lines
}

// same finds the lines a and b have in common, in order: all the others
// were deleted from a, or inserted into b, and there are as few of those
// as can be, if they are no more than most. If there are more, what was
// found so far is kept, and the search goes on from there: the diff is as
// true as any other, only longer than it need be.
func same(a, b []string, most int) []block {
	x, y := numbered(a, b)
	end := 0 // the lines both end with
	for end < len(x) && end < len(y) && x[len(x)-1-end] == y[len(y)-1-end] {
		end++
	}
	x, y = x[:len(x)-end], y[:len(y)-end]
	var found []block
	i, j := 0, 0
	for i < len(x) && j < len(y) {
		blocks, di, dj := walk(x[i:], y[j:], most)
		for _, bl := range blocks {
			found = append(found, block{i + bl.a, j + bl.b, bl.n})
		}
		i, j = i+di, j+dj
	}
	if end > 0 {
		found = append(found, block{len(x), len(y), end})
	}
	return found
}

// numbered gives equal lines equal numbers: those are quick to compare.
func numbered(a, b []string) (x, y []int32) {
	ids := map[string]int32{}
	number := func(lines []string) []int32 {
		out := make([]int32, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	return number(a), number(b)
}

// walk is Myers's algorithm. Put a along the top of a grid and b down its
// side. A step to the right deletes a line of a, a step down inserts one
// of b; where the two lines are the same there is a slide, one right and
// one down, for free. The way from the top left to the bottom right with
// the fewest steps is the shortest diff.
//
// It goes out in rounds: after round d, far has the furthest point d
// steps can reach on every diagonal (k = x - y). The furthest is all one
// needs to know of a diagonal, and each comes from the round before, from
// the diagonal on its left or on its right. The way back is read from the
// rounds, kept in trace.
//
// It returns the blocks on the way, and how far into a and b that got: to
// the end of both, unless they are more than most steps apart.
func walk(a, b []int32, most int) (blocks []block, i, j int) {
	most = min(most, len(a)+len(b))
	far := make([]int32, 2*most+3)
	mid := most + 1 // far[mid+k] is diagonal k
	var trace [][]int32
	for d := 0; ; d++ {
		bestK, best := 0, -1
		for k := -d; k <= d; k += 2 {
			var x int
			switch {
			case d == 0:
			case k == -d, k != d && far[mid+k-1] < far[mid+k+1]:
				x = int(far[mid+k+1]) // down: b's line comes in
			default:
				x = int(far[mid+k-1]) + 1 // right: a's line goes
			}
			y := x - k
			for x < len(a) && y < len(b) && a[x] == b[y] {
				x, y = x+1, y+1
			}
			far[mid+k] = int32(x)
			if x <= len(a) && y <= len(b) && x+y > best {
				bestK, best = k, x+y
			}
		}
		trace = append(trace, append([]int32(nil), far[mid-d:mid+d+1]...))
		if best == len(a)+len(b) || d == most {
			x := int(far[mid+bestK])
			return back(trace, bestK), x, x - bestK
		}
	}
}

// back reads the way to diagonal k of the last round out of the rounds,
// from its end to its start.
func back(trace [][]int32, k int) []block {
	at := func(d, k int) int { return int(trace[d][k+d]) }
	var blocks []block
	for d := len(trace) - 1; d >= 0; d-- {
		x := at(d, k)
		from, prev := 0, k // where the slide that ends at x began
		switch {
		case d == 0:
		case k == -d, k != d && at(d-1, k-1) < at(d-1, k+1):
			prev = k + 1
			from = at(d-1, prev)
		default:
			prev = k - 1
			from = at(d-1, prev) + 1
		}
		if n := x - from; n > 0 {
			blocks = append(blocks, block{from, from - k, n})
		}
		k = prev
	}
	slices.Reverse(blocks)
	return blocks
}

// hunks is the diff of two texts, "@@ -1,4 +1,5 @@" and its lines, for
// each place they differ; and how many lines came and went.
func hunks(old, new string) (text string, added, deleted int) {
	a, b := split(old), split(new)
	// The changes: what is between two blocks.
	type change struct{ a, a2, b, b2 int } // lines a to a2 became b to b2
	var changes []change
	var at block // the end of the block before
	for _, bl := range append(same(a, b, maxEdits), block{a: len(a), b: len(b)}) {
		if bl.a > at.a || bl.b > at.b {
			changes = append(changes, change{at.a, bl.a, at.b, bl.b})
		}
		at = block{a: bl.a + bl.n, b: bl.b + bl.n}
	}
	var out strings.Builder
	line := func(op byte, l string) {
		out.WriteByte(op)
		out.WriteString(l)
		if !strings.HasSuffix(l, "\n") {
			out.WriteString("\n\\ No newline at end of file\n")
		}
	}
	for len(changes) > 0 {
		// A hunk: changes whose surroundings touch.
		n := 1
		for n < len(changes) && changes[n].a-changes[n-1].a2 <= 2*context {
			n++
		}
		first, last := changes[0], changes[n-1]
		above := min(context, first.a)
		below := min(context, len(a)-last.a2)
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", span(first.a-above, last.a2+below), span(first.b-above, last.b2+below))
		i := first.a - above
		for _, c := range changes[:n] {
			for ; i < c.a; i++ {
				line(' ', a[i])
			}
			for ; i < c.a2; i++ {
				line('-', a[i])
			}
			for _, l := range b[c.b:c.b2] {
				line('+', l)
			}
			deleted, added = deleted+c.a2-c.a, added+c.b2-c.b
		}
		for ; i < last.a2+below; i++ {
			line(' ', a[i])
		}
		changes = changes[n:]
	}
	return out.String(), added, deleted
}

// span is the lines from i up to j the way a hunk's header has them: the
// first one's number, counted from 1, and how many, left out if it is 1.
// No lines at all are "after line i".
func span(i, j int) string {
	switch j - i {
	case 0:
		return fmt.Sprintf("%d,0", i)
	case 1:
		return fmt.Sprint(i + 1)
	}
	return fmt.Sprintf("%d,%d", i+1, j-i)
}
