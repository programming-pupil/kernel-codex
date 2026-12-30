package unifiedexec

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/vt"
)

// Lesson 94: of a program that fills the screen, the model gets the screen.

// The size of a command's terminal, in characters. Codex's too
// (TerminalSize's default, utils/pty/src/process.rs); nothing resizes it
// later there either.
const (
	termRows = 24
	termCols = 80
)

// drawn is what a program has on the whole screen at a time.
type drawn struct {
	vt.Picture
	over  bool // the program has ended, and left it so
	still bool // it is what it was before the call
}

// look is what a program that fills the screen has on it now; nil: none does.
func (k *kept) look() *drawn {
	if k.term == nil || !k.term.Full() {
		return nil
	}
	return &drawn{Picture: k.term.Look()}
}

// look is what a program that fills the screen has on it now; nil: none does.
func (c *command) look() *drawn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pending.look()
}

// A program draws in many small writes, and what is on the screen between two of them is
// half of the old and half of the new. One that has written nothing for drawnWait has
// drawn what it was going to: vim, less, pico and a menu in curses were done within a
// millisecond or so of their first byte. One that draws without end, a clock or a game,
// is looked at in the middle of it after drawingWait.
const (
	drawnWait   = 50 * time.Millisecond
	drawingWait = 500 * time.Millisecond
)

// drawing waits for c to be done with what it is drawing, if it fills the screen. It
// never makes a call shorter: a program may think before it draws, and how long only
// the model can guess (yield_time_ms).
func drawing(ctx context.Context, c *command) error {
	end := time.Now().Add(drawingWait)
	for {
		d := min(c.drawnIn(), time.Until(end))
		if d <= 0 {
			return nil
		}
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-c.exited:
			t.Stop()
			return wait(ctx, c, time.Now().Add(postExitWait))
		case <-t.C:
		}
	}
}

// drawnIn is how long to wait before looking whether c is done drawing; 0: it is.
func (c *command) drawnIn() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch t := c.pending.term; {
	case c.hasExited() || t == nil || !t.Full():
		return 0
	case t.Painting(): // it says so
		return drawnWait
	}
	return drawnWait - time.Since(c.wrote)
}

// answers is what the terminal answers the command, since it was last asked.
//
// These are not the model's words, nor the user's: nobody but the command gets them,
// and what it does with them is its business. A terminal that echoes shows them, though,
// as every terminal does.
func (k *kept) answers() []byte {
	if k.term == nil {
		return nil
	}
	return k.term.Answers()
}

// keys is what to type for s: an arrow key is what the command asked for it to be.
func (c *command) keys(s string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending.term == nil {
		return s
	}
	return c.pending.term.Keys(s)
}

// since says of p's screen whether it is what it was before the call that read p.
//
// It does not say that of what the model saw last. It would have to be there to look
// at: it is not, if the turn was stopped before the answer to that call was in, nor
// after a rollback, nor once the history was compacted. So the model gets the whole
// screen each time, too, and not the rows that changed.
func (p *piece) since(before *drawn) {
	if p.screen == nil || before == nil {
		return
	}
	a, b := p.screen.Picture, before.Picture
	p.screen.still = a.Row == b.Row && a.Before == b.Before && a.After == b.After && slices.Equal(a.Lines, b.Lines)
}

// text is s as the model reads it, cut to l, which only one with hundreds of accents
// on its characters ever is.
//
// What stands out is marked where it is. Told below, by its row, the model looked for
// it in the wrong place. Of two places, it is told which was drawn last: that is all
// there is to say that a question is open on top of a list, and not told, the model
// pressed Enter on its < No >, three times of three.
func (s *drawn) text(l excerpt.Limit) string {
	what := fmt.Sprintf("this program fills the screen, %d rows of %d columns. What is on it now", termRows, termCols)
	switch {
	case s.over:
		what = "this program filled the screen when it ended. What was on it"
	case s.still:
		what += ", the same as before this call"
	}
	if len(s.Lines) == 0 {
		return "[kcodex: " + what + ": nothing]"
	}
	var notes []string
	if s.Marked {
		last := ""
		if s.Last != "" {
			last = fmt.Sprintf(`; "%s" was highlighted last`, s.Last)
		}
		notes = append(notes, "What is between "+vt.Open+" and "+vt.Close+" is highlighted"+last+".")
	}
	if s.Row > 0 && !s.over {
		notes = append(notes, fmt.Sprintf("The cursor is in row %d%s.", s.Row, s.around()))
	}
	t := "[kcodex: " + what + ":]\n" + strings.Join(s.Lines, "\n")
	if len(notes) > 0 {
		t += "\n[kcodex: " + strings.Join(notes, " ") + "]"
	}
	return excerpt.Middle(t, l)
}

// around says between what the cursor is.
func (s *drawn) around() string {
	switch {
	case s.Before != "" && s.After != "":
		return fmt.Sprintf(`, after "%s", before "%s"`, s.Before, s.After)
	case s.Before != "":
		return fmt.Sprintf(`, after "%s", at the end`, s.Before)
	case s.After != "":
		return fmt.Sprintf(`, before "%s"`, s.After)
	}
	return ", which is empty"
}
