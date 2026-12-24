package unifiedexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

// Lesson 51: typing at a command's terminal.

// InputNotTakenError is what write_stdin gets when the command has not
// taken all of the input by the time the call must answer: it does not
// read its terminal, and a terminal holds only so much for it, about 1 KB
// on macOS. The rest was not written; nor is it kept for later.
type InputNotTakenError struct{ Taken, Total int }

func (e InputNotTakenError) Error() string {
	return fmt.Sprintf("the command took %d of the %d bytes, and is not reading its input", e.Taken, e.Total)
}

// interruptWait is how long a Ctrl-C may wait to get into the terminal
// before the command is sent the signal itself.
const interruptWait = 100 * time.Millisecond

// typeIn types s at the terminal master is the master of: it writes the
// bytes, as they are. What they mean is the terminal's to say, and the
// command's: a Ctrl-C, "\u0003", becomes SIGINT to the group in the
// foreground, a Ctrl-D, "\u0004", the end of the input, unless the
// command has turned that off, as an editor does, to read the keys
// themselves.
//
// The write waits, until deadline or the end of ctx, for a command that
// does not read. Codex hands the bytes to a task that writes them, and
// answers without waiting for it: the model is not told, and a Ctrl-C
// sent later lines up behind them.
func typeIn(ctx context.Context, master *os.File, s string, deadline time.Time) error {
	if s == interrupt {
		if d := time.Now().Add(interruptWait); d.Before(deadline) {
			deadline = d
		}
	}
	if err := master.SetWriteDeadline(deadline); err != nil {
		return err
	}
	fired := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = master.SetWriteDeadline(time.Unix(1, 0)) // long past: the write returns now
		close(fired)
	})
	n, err := master.WriteString(s)
	if !stop() {
		<-fired // or it might cut the next write short
		if err != nil {
			return ctx.Err()
		}
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return err
	}
	if s == interrupt {
		// The terminal is full of input nobody reads, and takes no more,
		// not even this. It would have sent a signal: so does kcodex.
		return interruptForeground(master)
	}
	return InputNotTakenError{Taken: n, Total: len(s)}
}
