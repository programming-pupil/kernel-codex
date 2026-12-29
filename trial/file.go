package trial

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/environment"
)

// Read reads a trial from the TOML file at path; the files it names are
// looked for beside it. A key it does not know is an error: a "guards = true"
// passed over is a trial that says another thing.
func Read(path string) (*Trial, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f file
	dec := toml.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		if strict := (*toml.StrictMissingError)(nil); errors.As(err, &strict) {
			return nil, fmt.Errorf("%s: no such key: %s", path, strings.Join(strict.Errors[0].Key(), "."))
		}
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	t, err := f.trial(filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

// file is a trial as it is written down.
type file struct {
	Runs int         `toml:"runs"`
	A    fileVersion `toml:"a"`
	B    fileVersion `toml:"b"`
	Task []fileTask  `toml:"task"`
	// Environment has the names the model reads.
	Environment *struct {
		Cwd      string `toml:"cwd"`
		Shell    string `toml:"shell"`
		OS       string `toml:"os"`
		Date     string `toml:"current_date"`
		Timezone string `toml:"timezone"`
	} `toml:"environment"`
	AgentsMD string `toml:"agents_md"`
}

type fileVersion struct {
	Name         string `toml:"name"`
	Find         string `toml:"find"`
	Put          string `toml:"put"`
	Instructions string `toml:"instructions"` // a file
}

type fileTask struct {
	Name    string      `toml:"name"`
	Say     string      `toml:"say"`
	History string      `toml:"history"` // a file: the input's items, JSON
	Runs    int         `toml:"runs"`
	Guard   bool        `toml:"guard"`
	Good    fileCheck   `toml:"good"`
	Bad     fileCheck   `toml:"bad"`
	Known   []fileKnown `toml:"known"`
}

type fileCheck struct {
	Calls   string `toml:"calls"`
	NoCalls string `toml:"no_calls"`
	Says    string `toml:"says"`
	NoSays  string `toml:"no_says"`
}

type fileKnown struct {
	Is    string   `toml:"is"`
	Calls []string `toml:"calls"`
	Says  string   `toml:"says"`
	Reply string   `toml:"reply"` // a file: a reply that came
}

var plainName = regexp.MustCompile(`^[\p{L}\p{N}_-]+$`)

func (f file) trial(dir string) (*Trial, error) {
	t := &Trial{Environment: (*environment.Context)(f.Environment), AgentsMD: f.AgentsMD}
	var err error
	if t.A, err = f.A.version(dir, "a"); err != nil {
		return nil, fmt.Errorf("a: %w", err)
	}
	if t.B, err = f.B.version(dir, "b"); err != nil {
		return nil, fmt.Errorf("b: %w", err)
	}
	seen := map[string]bool{}
	for i, ft := range f.Task {
		task, err := ft.task(dir, f.Runs)
		if err != nil {
			return nil, fmt.Errorf("task %d (%s): %w", i+1, cmp.Or(ft.Name, "no name"), err)
		}
		if seen[task.Name] { // its replies would be taken for the other's
			return nil, fmt.Errorf("two tasks are named %s", task.Name)
		}
		seen[task.Name] = true
		t.Tasks = append(t.Tasks, task)
	}
	if !slices.ContainsFunc(t.Tasks, func(t Task) bool { return !t.Guard }) {
		return nil, errors.New("no task to see a gain in: they need one that is no guard")
	}
	return t, nil
}

func (f fileVersion) version(dir, name string) (Version, error) {
	v := Version{Name: cmp.Or(f.Name, name), Find: f.Find, Put: f.Put}
	switch {
	case f.Instructions != "" && (f.Find != "" || f.Put != ""):
		return v, errors.New("instructions are all of it: no find or put with them")
	case f.Put != "" && f.Find == "":
		return v, errors.New("put needs a find: what to put it in the place of")
	case f.Instructions != "":
		b, err := os.ReadFile(filepath.Join(dir, f.Instructions))
		text := strings.TrimRight(string(b), "\n") // as model_instructions_file is read
		v.Instructions = &text
		return v, err
	}
	return v, nil
}

func (f fileTask) task(dir string, runs int) (t Task, err error) {
	t = Task{Name: f.Name, Runs: cmp.Or(f.Runs, runs), Guard: f.Guard}
	switch {
	case !plainName.MatchString(f.Name):
		return t, errors.New("a name is letters, digits, - and _: its replies are kept under it")
	case t.Runs < 1:
		return t, errors.New("runs: how many times each version is tried")
	case (f.Say == "") == (f.History == ""):
		return t, errors.New("one of say and history: what the model is asked")
	case f.Say != "":
		t.Input = []codexapi.Item{codexapi.UserMessage(f.Say)}
	default:
		b, err := os.ReadFile(filepath.Join(dir, f.History))
		if err != nil {
			return t, err
		}
		if err := json.Unmarshal(b, &t.Input); err != nil {
			return t, fmt.Errorf("%s: %w", f.History, err)
		}
	}
	if t.Judge.Good, err = f.Good.check(); err != nil {
		return t, fmt.Errorf("good: %w", err)
	}
	if t.Judge.Bad, err = f.Bad.check(); err != nil {
		return t, fmt.Errorf("bad: %w", err)
	}
	if !t.Judge.Good.asks() {
		return t, errors.New("good: what is a good reply? One of calls, no_calls, says, no_says")
	}
	for i, k := range f.Known {
		known, err := k.known(dir)
		if err != nil {
			return t, fmt.Errorf("known %d: %w", i+1, err)
		}
		t.Known = append(t.Known, known)
	}
	return t, t.Judge.Try(t.Known)
}

func (f fileCheck) check() (c Check, err error) {
	for _, p := range []struct {
		to   **regexp.Regexp
		expr string
	}{{&c.Calls, f.Calls}, {&c.NoCalls, f.NoCalls}, {&c.Says, f.Says}, {&c.NoSays, f.NoSays}} {
		if p.expr == "" {
			continue
		}
		if *p.to, err = regexp.Compile(p.expr); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (f fileKnown) known(dir string) (k Known, err error) {
	is := slices.Index([]string{Unclear.String(), Good.String(), Bad.String()}, f.Is)
	if is < 0 {
		return k, fmt.Errorf("is: %q is none of good, bad, unclear", f.Is)
	}
	k.Is = Verdict(is)
	if f.Reply != "" {
		r, err := readReply(filepath.Join(dir, f.Reply))
		if err != nil {
			return k, err
		}
		k.Item = r.Output
	}
	for _, call := range f.Calls {
		name, args, _ := strings.Cut(call, " ")
		k.Item = append(k.Item, codexapi.Item{Type: "function_call", Name: name, Arguments: args})
	}
	if f.Says != "" {
		k.Item = append(k.Item, codexapi.Item{Type: "message", Role: "assistant", Content: []codexapi.ContentPart{{Type: "output_text", Text: f.Says}}})
	}
	return k, nil
}

// readReply reads a reply kept in a file: as the Responses API sends one
// that is not streamed. One not whole is no reply: what it would have done
// next, nobody knows.
func readReply(path string) (*codexapi.Response, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r codexapi.Response
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.Status != "completed" {
		return nil, fmt.Errorf("%s is not a whole reply: status %q", path, r.Status)
	}
	return &r, nil
}
