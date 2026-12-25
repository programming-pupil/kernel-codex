package codemode

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/dop251/goja"
)

// Lesson 73: what one script leaves for the next. A script that fetched two
// thousand orders to add them up has them in its variables, and those go
// with it. store puts a value away, load gives it back to a later script:
// the model pays for no token of it, and no call is made twice.

const (
	// maxValue is how long a value may be, as JSON, maxStored how long all
	// of a session's are together, maxKeys how many. They stay in the memory
	// of this process for as long as the session does. Codex has no limit.
	maxValue  = 4 << 20
	maxStored = 16 << 20
	maxKeys   = 100
	maxKey    = 200
)

// Store is what the scripts of a session keep for each other, each value
// under a key. It has them as JSON: a value is copied as it goes in and as
// it comes out, and no script holds anything of another's. It is safe for
// use by many goroutines; its zero value is empty.
//
// What a script stores is there at once, for the scripts that run beside it
// too, and stays if the script fails later or is stopped: like all else it
// has done. In Codex a script works on a copy, made as it starts, and what
// it stored is added when it is over: one that is stopped has stored
// nothing (commit_completion, code-mode-runtime/src/session_runtime/mod.rs).
//
// It is memory, and goes with the session: a session resumed starts with an
// empty one. So it is in Codex.
type Store struct {
	mu     sync.Mutex
	values map[string]string
	bytes  int
}

// Stored is a value put away: how long it is, as JSON.
type Stored struct {
	Key   string
	Bytes int
}

func (s Stored) String() string { return fmt.Sprintf("%q (%s)", s.Key, size(s.Bytes)) }

// put keeps value, JSON, under key, in the place of what was there. The
// error says what to do instead: then what was there still is.
func (s *Store) put(key, value string) error {
	if len(key) > maxKey {
		return fmt.Errorf("the key is %d bytes long, more than %d", len(key), maxKey)
	}
	if len(value) > maxValue {
		return fmt.Errorf("the value is %s as JSON, more than %s: store only the fields you need", size(len(value)), size(maxValue))
	}
	if !json.Valid([]byte(value)) { // it is JSON's own words: only too deep a value is not valid
		return fmt.Errorf("the value has too many levels, one in the other, to be read back")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, there := s.values[key]
	if !there && len(s.values) >= maxKeys {
		return fmt.Errorf("there are %d keys, and no more can be: put several values in one object, under one key", maxKeys)
	}
	if total := s.bytes - len(old) + len(value); total > maxStored {
		return fmt.Errorf("%s would be stored in all, more than %s. Make room: store(key, null) for what you are done with. There is %s",
			size(total), size(maxStored), Sizes(s.list(), 5))
	}
	if s.values == nil {
		s.values = map[string]string{}
	}
	s.values[key] = value
	s.bytes += len(value) - len(old)
	return nil
}

func (s *Store) get(key string) (value string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok = s.values[key]
	return value, ok
}

// List is what there is, the longest first.
func (s *Store) List() []Stored {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

func (s *Store) list() []Stored {
	var all []Stored
	for k, v := range s.values {
		all = append(all, Stored{k, len(v)})
	}
	slices.SortFunc(all, func(a, b Stored) int {
		if a.Bytes != b.Bytes {
			return b.Bytes - a.Bytes
		}
		return strings.Compare(a.Key, b.Key)
	})
	return all
}

// Sizes says what all are, the first most of them, and how many more.
func Sizes(all []Stored, most int) string {
	var said []string
	for i, s := range all {
		if i == most {
			said = append(said, fmt.Sprintf("%d more", len(all)-most))
			break
		}
		said = append(said, s.String())
	}
	return strings.Join(said, ", ")
}

// size is n bytes in words: "812 B", "81.2 KB", "3.4 MB".
func size(n int) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return strings.Replace(fmt.Sprintf("%.1f KB", float64(n)/(1<<10)), ".0 ", " ", 1)
	}
	return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/(1<<20)), ".0 ", " ", 1)
}

// put is the script's store(key, value), value being JSON by now. It
// returns what is wrong, "" for nothing.
//
// It takes the run's lock, as Take does: what a script is said to have
// stored is there, and what is not said is not. One that was stopped, and is
// still in some function, stores nothing any more.
func (r *run) put(key, value string) (wrong string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ""
	}
	if err := r.kept.put(key, value); err != nil {
		return err.Error()
	}
	r.stored = slices.DeleteFunc(r.stored, func(s Stored) bool { return s.Key == key })
	r.stored = append(r.stored, Stored{key, len(value)})
	return ""
}

// get is the script's load(key): the JSON, if there is any. A key that has
// nothing is noted: a script that takes undefined for an empty list gives a
// wrong answer that looks right.
func (r *run) get(key string) (value string, ok bool) {
	if v, ok := r.kept.get(key); ok {
		return v, true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.missed, key) && len(r.missed) < maxKeys {
		r.missed = append(r.missed, key)
	}
	return "", false
}

// store and load are the two as the engine calls them.
func (r *run) store(fc goja.FunctionCall) goja.Value {
	return r.vm.ToValue(r.put(fc.Argument(0).String(), fc.Argument(1).String()))
}

func (r *run) load(fc goja.FunctionCall) goja.Value {
	if v, ok := r.get(fc.Argument(0).String()); ok {
		return r.vm.ToValue(v)
	}
	return goja.Undefined()
}

// keeps is what there is to say of the store since it was last asked: what
// the script stored, and, at its end, which keys it looked for that have
// nothing still. One it went on to store itself, after load("seen") ?? [],
// is no miss. The run's mu is held.
func (r *run) keeps() (stored []Stored, missed []string) {
	stored, r.stored = r.stored, nil
	if !r.final {
		return stored, nil
	}
	for _, key := range r.missed {
		if _, ok := r.kept.get(key); !ok {
			missed = append(missed, key)
		}
	}
	r.missed = nil
	return stored, missed
}
