package trial

import (
	"errors"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Outcome is how one task went.
type Outcome struct {
	Tally
	UnclearA, UnclearB int
}

// Judged is a reply and what the task's Judge says of it.
type Judged struct {
	Name    string // as it is kept: "door-a-03"
	Verdict Verdict
	Reply   *codexapi.Response
}

// ErrMissing: replies are missing, and what is there is not told: 4 of 5
// against 1 of 5 halfway makes one stop, and call it done.
var ErrMissing = errors.New("not all replies are in")

// Judge judges the replies, all of them or none: an Outcome for each task,
// in their order, and each reply by itself.
func (k *Kept) Judge() ([]Outcome, []Judged, error) {
	if n := len(k.Missing()); n > 0 {
		return nil, nil, fmt.Errorf("%w: %d of %d to come", ErrMissing, n, len(k.reqs))
	}
	outs := make([]Outcome, len(k.t.Tasks))
	var all []Judged
	for i, task := range k.t.Tasks {
		o := &outs[i]
		o.Runs = task.Runs
		for _, version := range []string{"a", "b"} {
			good, unclear := &o.A, &o.UnclearA
			if version == "b" {
				good, unclear = &o.B, &o.UnclearB
			}
			for run := 1; run <= task.Runs; run++ {
				name := k.t.name(Request{Task: i, Version: version, Run: run})
				v := task.Judge.Of(k.replies[name].Output)
				switch v {
				case Good:
					*good++
				case Unclear:
					*unclear++
				}
				all = append(all, Judged{name, v, k.replies[name]})
			}
		}
	}
	return outs, all, nil
}

// Split are the tallies of the tasks to see a gain in, and of the guards.
func (t *Trial) Split(outs []Outcome) (gain, guards []Tally) {
	for i, o := range outs {
		if t.Tasks[i].Guard {
			guards = append(guards, o.Tally)
		} else {
			gain = append(gain, o.Tally)
		}
	}
	return gain, guards
}
