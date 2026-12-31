package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
)

// Lesson 109: kcodex exec handoff has a session write down what another one needs for a job,
// and kcodex exec -from starts that one. Between the two is a file, and whoever wants to read
// and change it; who does not, puts a | there. Codex's TUI has its own way for a plan alone,
// "Yes, clear context and implement", and shows the plan before it asks.

// readBrief is what the draft in the file from says, "-" for stdin.
func readBrief(from string, stdin io.Reader) (*kc.Brief, error) {
	in := stdin
	if from != "-" {
		f, err := os.Open(from)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	text, err := readStdin(in)
	switch {
	case errors.Is(err, errEmptyStdin):
		return nil, errors.New("there is nothing in it: no hand-off was written")
	case err != nil:
		return nil, err
	}
	return kc.ParseBrief(text)
}

// freeFor says whether a draft can go to file: not onto something that is there. It may be
// a draft that somebody has worked on.
func freeFor(file string) error {
	if _, err := os.Lstat(file); err == nil {
		return fmt.Errorf("%s is there already", file)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// writeDraft writes the draft to file, for its owner alone: it is what was said to a model.
func writeDraft(file, draft string) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(draft)
	return errors.Join(err, f.Close())
}

// handingOff says that the model writes now, and what of.
func handingOff(ev engine.HandingOff) string {
	who := "the model"
	if ev.By != "" {
		who = ev.By
	}
	s := fmt.Sprintf("the conversation has about %s tokens, and %s of yours in it: %s picks what the job needs",
		thousands(int(ev.Size.Total())), plural(ev.Said, "paragraph"), who)
	switch ev.Why {
	case engine.SmallerWindow:
		s += ", for it answered last, and takes more"
	case engine.TookLess:
		s += ", for it answered last, and has read all of it"
	}
	if ev.From != engine.FromHistory {
		s += ", from " + writtenOf(ev.From)
	}
	return s
}

// handedOff says what to look for in the draft: what is not in it can only be seen by who
// knows that it should be. And it says now what no session of a model with that window would
// start with: the draft is about to be changed anyway.
func (p *execPrinter) handedOff(b *kc.Brief, file string, window int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, "%s %d of the %s of yours still hold, word for word", p.style("handed off:", bold), len(b.Said), plural(len(b.Said)+len(b.Left), "paragraph"))
	if len(b.Left) > 0 {
		fmt.Fprint(p.w, "; the others are in the draft too, set aside")
	}
	fmt.Fprintf(p.w, "; %s changed there\n", plural(len(b.From.Files), "file"))
	for _, name := range b.From.Missing {
		fmt.Fprintln(p.w, p.style("the notes name a file that is not there: "+harmless(name), yellow))
	}
	if err := b.Fits(window); err != nil {
		fmt.Fprintln(p.w, p.style(err.Error(), yellow))
	}
	if file == "" {
		file = "FILE, once it is in one"
	} else {
		file = shellQuote(file)
	}
	fmt.Fprintln(p.w, p.style("read the draft, and change it; a new session starts with it: kcodex exec -from "+file, dim))
}
