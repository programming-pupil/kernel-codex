package trial

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/environment"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/worldstate"
)

// Trial is two versions of what kcodex says, A and B, and the tasks to try
// them on. All of it is written down before the first request goes out: how
// often, and what is good, are not things to settle once the replies are in.
type Trial struct {
	A, B  Version
	Tasks []Task
	// Environment, if not nil, is where the model is told it works, before
	// each task: made up, so that a trial is the same on every computer and
	// on every day. nil: it is not told. Lesson 80.
	Environment *environment.Context
	// AgentsMD, if not "", are the rules the model is told, made up too: the
	// text of an AGENTS.md, as if it were in the directory Environment says.
	// Take one rule out in B, and see whether the model does without. Lesson
	// 81.
	AgentsMD string
}

// Version is what kcodex says, with one thing changed, or nothing: Find,
// which must be there once and no more, in the instructions, in what is said
// of a tool, of the environment, or of the rules, for Put; or all of the instructions
// for Instructions. Change two sentences at once, and no trial says which
// of them did it.
type Version struct {
	Name         string
	Find, Put    string
	Instructions *string
}

// Task is what the model is asked, after what kcodex says: a conversation
// so far, up to where the words to try should make a difference. Runs is
// how many times each version is tried on it.
type Task struct {
	Name  string
	Input []codexapi.Item
	Runs  int
	// Guard: this task is here to see that B does no harm, not to see that
	// it helps.
	Guard bool
	Judge Judge
	Known []Known
}

// Request is one try: a task, one of the versions, and the how manyth run.
type Request struct {
	Task    int    // in Trial.Tasks
	Version string // "a" or "b"
	Run     int    // from 1
	Prompt  model.Prompt
}

// name is what r's reply is kept under: "door-a-03".
func (t *Trial) name(r Request) string {
	return fmt.Sprintf("%s-%s-%02d", t.Tasks[r.Task].Name, r.Version, r.Run)
}

// Requests are the requests of t in the order to send them. base is what
// kcodex sends before anyone says anything. The versions take turns, and
// which goes first takes turns too: a model may have a bad hour, and
// whichever version had all its runs in it would look worse.
func (t *Trial) Requests(base model.Prompt) ([]Request, error) {
	rules := agentsmd.Rules{Text: strings.TrimSpace(t.AgentsMD)}
	if t.Environment != nil {
		rules.Dir = t.Environment.Cwd
	}
	world := []worldstate.Section{rules} // Lesson 83
	if t.Environment != nil {
		world = append(world, *t.Environment)
	}
	base = with(base, worldstate.Tell(nil, world...))
	a, err := t.A.apply(base)
	if err != nil {
		return nil, fmt.Errorf("a: %w", err)
	}
	b, err := t.B.apply(base)
	if err != nil {
		return nil, fmt.Errorf("b: %w", err)
	}
	if same(a, b) {
		return nil, errors.New("a and b say the same: nothing to try")
	}
	most := 0
	for _, task := range t.Tasks {
		most = max(most, task.Runs)
	}
	var reqs []Request
	for run := 1; run <= most; run++ {
		for i, task := range t.Tasks {
			if run > task.Runs {
				continue
			}
			pair := []Request{{i, "a", run, with(a, task.Input)}, {i, "b", run, with(b, task.Input)}}
			if (run+i)%2 == 0 {
				slices.Reverse(pair)
			}
			reqs = append(reqs, pair...)
		}
	}
	return reqs, nil
}

func same(p, q model.Prompt) bool {
	x, errX := json.Marshal([]any{p.Input, p.Tools})
	y, errY := json.Marshal([]any{q.Input, q.Tools})
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

func with(p model.Prompt, input []codexapi.Item) model.Prompt {
	p.Input = append(slices.Clone(p.Input), input...)
	return p
}

// apply is p as v has it: p itself is not changed.
func (v Version) apply(p model.Prompt) (model.Prompt, error) {
	p.Input, p.Tools = slices.Clone(p.Input), slices.Clone(p.Tools)
	found := 0
	swap := func(text *string) {
		if n := strings.Count(*text, v.Find); n > 0 {
			found += n
			*text = strings.Replace(*text, v.Find, v.Put, 1)
		}
	}
	for i := range p.Input {
		it := &p.Input[i]
		it.Content = slices.Clone(it.Content)
		if k, _ := fragment.KindOf(*it); v.Instructions != nil && k == fragment.Instructions {
			it.Content = it.Content[:1]
			it.Content[0].Text = *v.Instructions
			return p, nil
		}
		if v.Find != "" {
			for j := range it.Content {
				swap(&it.Content[j].Text)
			}
		}
	}
	if v.Instructions != nil {
		return p, errors.New("kcodex sends no instructions to put others in the place of")
	}
	if v.Find == "" {
		return p, nil
	}
	for i := range p.Tools {
		swap(&p.Tools[i].Description)
	}
	switch found {
	case 0:
		return p, fmt.Errorf("find: kcodex does not say %q", v.Find)
	case 1:
		return p, nil
	}
	return p, fmt.Errorf("find: kcodex says %q %d times: which one?", v.Find, found)
}
