package unifiedexec

import (
	"bytes"
	"io"
	"slices"

	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/vt"
	"github.com/programming-pupil/kernel-codex/wash"
)

// Lesson 93: the model reads of an output what a person would have seen of it.

// kept is what a command wrote since somebody last read it, twice: as it came,
// for a script, which works on the bytes, and for whoever sits at the screen;
// and washed (package wash), for the model. Of each there is as much as a
// headTail keeps, so that a command that draws its progress for an hour costs
// 2 MiB, and what it said in between is there: of what is to be seen of such an
// output, hardly anything is ever dropped.
//
// It is washed as it comes, and before the headTail drops any of it. Washed
// afterwards, it would be the first half megabyte of a progress bar and the
// last.
type kept struct {
	raw    *headTail
	clean  *headTail    // raw, if nothing is washed, nor drawn
	term   *vt.Terminal // writes to washer, or clean, but for what is drawn on the whole screen; nil: that is not told apart. Lesson 94
	washer *wash.Washer // writes to clean; nil: nothing is washed

	colored bool // it was in color, and is not in clean
}

func newKept(washed bool) *kept {
	k := &kept{raw: newHeadTail(maxOutputBytes)}
	if k.clean = k.raw; washed {
		k.clean = newHeadTail(maxOutputBytes)
		k.washer = wash.New(toClean{k})
	}
	return k
}

// onScreen has what comes go through a terminal first: what a program that fills the
// screen draws stays there, for the model to see it as it is then. Lesson 94.
func (k *kept) onScreen() {
	var next io.Writer = toClean{k}
	if k.washer != nil {
		next = k.washer
	} else {
		k.clean = newHeadTail(maxOutputBytes)
	}
	k.term = vt.New(termRows, termCols, next)
}

// toClean writes to what is k's clean now: take changes it.
type toClean struct{ k *kept }

func (c toClean) Write(p []byte) (int, error) { return c.k.clean.Write(p) }

// Write never fails.
func (k *kept) Write(p []byte) (int, error) {
	switch {
	case k.term != nil:
		_, _ = k.term.Write(p)
	case k.washer != nil:
		_, _ = k.washer.Write(p)
	}
	return k.raw.Write(p)
}

// piece is what was kept of an output between two readings of it.
type piece struct {
	*headTail            // washed, if it is to be
	raw       *headTail  // as it came
	color     string     // what the model is to know of its colors: wash.InColor, or nothing
	screen    *drawn     // what a program that fills the screen has on it now, if one does. Lesson 94
	lines     spill.Part // which lines of all a command wrote (command.take). Lesson 92
	over      bool       // the last one
}

// now is what came since the last take. over says that no more comes: then a code
// that is not complete is none, and what looked like one is text.
func (k *kept) now(over bool) piece {
	p := piece{raw: k.raw, screen: k.look(), over: over}
	if over && k.term != nil {
		k.term.Close()
	}
	if k.washer != nil {
		if over {
			k.washer.Close()
		} else {
			k.washer.Flush()
		}
		if k.colored = k.washer.Colored() || k.colored; k.colored && !k.clean.empty() {
			p.color = wash.InColor
		}
	}
	p.headTail = k.clean
	return p
}

// take is now, and starts afresh.
func (k *kept) take(over bool) piece {
	p := k.now(over)
	k.raw, k.colored = newHeadTail(maxOutputBytes), false
	if k.clean = k.raw; k.washer != nil || k.term != nil {
		k.clean = newHeadTail(maxOutputBytes)
	}
	return p
}

// changed says whether washing it made a difference.
func (p piece) changed() bool {
	a, b := p.headTail, p.raw
	return a.omitted != b.omitted || !bytes.Equal(slices.Concat(a.head, a.tail), slices.Concat(b.head, b.tail))
}
