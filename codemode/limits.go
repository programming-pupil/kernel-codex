package codemode

import (
	"fmt"
	"runtime"
	"runtime/metrics"
	"sync"
	"time"
)

// Limits are what a script may use up. Waiting is free: a script that
// waits an hour for a build has computed nothing.
//
// They hold in the engine's own code: a loop that never ends, a list that
// grows for ever, a function that calls itself. A function of the language
// itself is Go code, and nothing stops that half way. Those that make as much
// as they are told to in one call are kept to a size (prelude.js); the rest
// can take a few times what they are given.
//
// In a process of its own (Host, Lesson 74), a script is stopped all the
// same: the process ends, whatever it is at. Memory is looked at from inside
// and from outside there (guard).
//
// In this process nothing ends it but itself: one that goes on for a minute
// does so, whoever waits (Run does not). And its memory is this program's:
// Memory is a look at the heap every few milliseconds, not a wall.
type Limits struct {
	// Busy is how long a script may compute, all in all.
	Busy time.Duration
	// Memory is how many bytes a script's process may use, its stacks
	// too. Without one, how many this program's heap may grow by while the
	// script computes: what else the program does meanwhile counts too.
	Memory uint64
	// Depth is how many calls deep a function may go.
	Depth int
	// Calls is how many calls of tools a script may make.
	Calls int
	// Shown is how many bytes of text a script may show before somebody
	// looks; what goes beyond is dropped, from the middle, and counted.
	Shown int
}

// DefaultLimits are those of a Script that sets none.
var DefaultLimits = Limits{Busy: 5 * time.Second, Memory: 256 << 20, Depth: 1000, Calls: 500, Shown: 1 << 20}

const (
	// maxSource is how long a script may be, in bytes. The engine reads one
	// by functions that call each other, 3 KB of stack for each bracket
	// within a bracket, and Go ends the whole program at 1 GB of stack.
	maxSource = 100_000
	// maxString and maxArray are how long a string or an array may get that
	// a script asks for by its length.
	maxString = 16 << 20
	maxArray  = 1 << 20
	// maxLevels is how many arrays, one in the other, flat goes through.
	maxLevels = 1000
	// maxTimers is how many timers may be set at a time, and longestTimer
	// how far off one may be: JavaScript has them no longer than that.
	maxTimers    = 1000
	longestTimer = (1<<31 - 1) * time.Millisecond
	// tick is how often a script that computes is looked at.
	tick = 10 * time.Millisecond
	// runtimeMemory is what a script's process may take beyond the script:
	// Go's own, and what it has not given back yet.
	runtimeMemory = 64 << 20
	// grace is how long Run waits for a script told to stop: past that, it
	// is in a function of the language's.
	grace = time.Second
)

// Why a script was stopped, in words for the model.
type tooLong struct{ limit time.Duration }

func (e tooLong) Error() string {
	return fmt.Sprintf("the script computed for %v, not counting the time it waited for tools, and was stopped. Is there a loop that does not end?", e.limit)
}

type tooMuch struct{ limit uint64 }

func (e tooMuch) Error() string {
	return fmt.Sprintf("the script took more than %d MB of memory, and was stopped. Take the data in parts, and keep only what you need", e.limit>>20)
}

const tooDeep = "RangeError: a function called itself too many times"

// watch looks at a script while it computes, and stops it at its limits.
type watch struct {
	limits Limits
	stop   func(reason error) // called once at most
	alone  bool               // the process is the script's: all of its memory counts (Lesson 74)

	mu    sync.Mutex
	timer *time.Timer // nil: the script does not compute
	since time.Time
	used  time.Duration // before since
	heap  uint64        // the heap as the script began, and what the program added to it while the script waited
	left  uint64        // the heap as the script last began to wait; 0: it has not begun
	fired bool
}

// on says the script begins to compute, off that it waits, or is over.
func (w *watch) on() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.since = time.Now()
	// What grew while the script waited is not its doing: it may wait for
	// an hour, and the program go on meanwhile. Lesson 72.
	if now := memory(); now > w.left {
		w.heap += now - w.left
	}
	w.timer = time.AfterFunc(tick, w.look)
}

func (w *watch) off() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.timer.Stop()
	w.timer = nil
	w.used += time.Since(w.since)
	w.left = memory()
}

func (w *watch) look() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timer == nil || w.fired {
		return // it stopped computing just now, or has been told
	}
	if w.used+time.Since(w.since) > w.limits.Busy {
		w.fired = true
		w.stop(tooLong{w.limits.Busy})
	} else if !w.full() {
		w.timer.Reset(tick)
	}
}

// check looks at the memory now, whether the script computes or not. Only
// where the process is the script's: else there is no telling whose it is.
func (w *watch) check() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.alone && !w.fired {
		w.full()
	}
}

// full stops a script that has taken more memory than it may. mu is held.
func (w *watch) full() bool {
	now, before := memory(), w.heap
	if w.alone {
		now, before = now+stacks(), 0
		if now > w.limits.Memory {
			// Some of it may be what the script has let go of, and Go has not
			// come to take back: 183 MB were seen on a busy machine, and 80 of
			// them in use. That is no reason to stop it. Lesson 75.
			runtime.GC()
			now = memory() + stacks()
		}
	}
	if now <= before || now-before <= w.limits.Memory {
		return false
	}
	w.fired = true
	w.stop(tooMuch{w.limits.Memory})
	return true
}

// memory is how much of the heap is in use, or was and has not been taken
// back yet. Reading it stops nothing, as runtime.ReadMemStats would.
func memory() uint64 { return metric("/memory/classes/heap/objects:bytes") }

// stacks is how much the stacks take.
func stacks() uint64 { return metric("/memory/classes/heap/stacks:bytes") }

func metric(name string) uint64 {
	s := []metrics.Sample{{Name: name}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}
