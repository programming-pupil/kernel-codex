package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/programming-pupil/kernel-codex/clock"
	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 68: the tools of time. Both are Codex's, name, namespace and
// words (core/src/tools/handlers/current_time.rs, sleep.rs).

// clockNamespace holds them; its description is part of what a model that
// was trained with them knows.
const (
	clockNamespace   = "clock"
	clockDescription = "Tools for reading and waiting on time."
)

// CurrTime is clock.curr_time: what time it is, by the turn's clock
// (Turn.Clock), in UTC, to the second. Nothing else in a request says what
// time it is.
func CurrTime() Tool {
	return Namespaced(clockNamespace, clockDescription, Parallel(Free(currTime{})))[0]
}

var currTimeSpec = codexapi.Tool{
	Type: "function", Name: "curr_time", Strict: false,
	Description: "Return the current time in UTC.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
}

type currTime struct{}

func (currTime) Spec() codexapi.Tool { return currTimeSpec }

func (currTime) Handle(_ context.Context, call Call) (string, error) {
	now, err := call.Turn.clock().Now()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errClock, err)
	}
	return clock.Say(now), nil
}

// maxSleep is how long one call may sleep, 12 hours, as in Codex.
const maxSleep = 12 * time.Hour

// Sleep is clock.sleep: the turn waits, for as long as the model says, or
// until something comes in for it (Turn.Came), whichever is first. Then the
// model gets its next request, with what came in.
//
// A command that sleeps, sleep 300 in exec_command, waits too, but holds a
// process, and hears nothing: a word from the user is read when the call
// that polls it is over. This is why Codex added the tool (pull request
// 28429). A command of the model's own that runs on is another matter: its
// end wakes nobody here, and write_stdin waits for just that.
//
// It runs alone: a call after it in the same reply is one the model wants
// made afterwards.
func Sleep() Tool {
	return Namespaced(clockNamespace, clockDescription, Free(sleep{}))[0]
}

var sleepSpec = codexapi.Tool{
	Type: "function", Name: "sleep", Strict: false,
	Description: "Pause execution for a specified duration. The sleep ends early when new input arrives for the active turn. Returns the elapsed wall-clock time.",
	Parameters: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
		`"duration_ms":{"type":"number","description":"How long to sleep in milliseconds. Must be between 1 and %d."}`+
		`},"required":["duration_ms"],"additionalProperties":false}`, maxSleep.Milliseconds())),
}

type sleep struct{}

func (sleep) Spec() codexapi.Tool { return sleepSpec }

func (sleep) Handle(ctx context.Context, call Call) (string, error) {
	var args struct {
		Duration int64 `json:"duration_ms"`
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return "", err
	}
	if args.Duration < 1 || args.Duration > maxSleep.Milliseconds() {
		return "", fmt.Errorf("duration_ms must be between 1 and %d", maxSleep.Milliseconds())
	}
	d := time.Duration(args.Duration) * time.Millisecond
	c := call.Turn.clock()
	start, err := c.Now()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errClock, err)
	}
	over, err := wait(ctx, c, d, call.Turn.Came)
	if err != nil {
		return "", err
	}
	end, err := c.Now()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errClock, err)
	}
	// Input may come as the time is up. Which of the two wait saw first is
	// chance; whether the time was up is not.
	slept := clock.Between(start, end)
	how := "Sleep interrupted by new input."
	if over || slept >= d {
		how = "Sleep completed."
	}
	return fmt.Sprintf("Wall time: %.4f seconds\n%s", slept.Seconds(), how), nil
}

// wait sleeps for d, or until something comes in; over says it was the
// former, as far as it could see.
func wait(ctx context.Context, c clock.Clock, d time.Duration, came func() <-chan struct{}) (over bool, err error) {
	var in <-chan struct{}
	if came != nil {
		in = came()
	}
	select {
	case <-in: // it is there already: a clock of the program's is not to run for nothing
		return false, nil
	default:
	}
	ctx, cancel := context.WithCancel(ctx) // the clock is let go of when something comes
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Sleep(ctx, d) }()
	select {
	case err := <-done:
		if err != nil && ctx.Err() == nil {
			err = fmt.Errorf("%w: %w", errClock, err)
		}
		return err == nil, err
	case <-in:
		return false, nil
	case <-ctx.Done(): // whether the clock hears of it or not
		return false, ctx.Err()
	}
}

// errClock is what the model reads if the clock fails: that it does not
// know the time, so that it does not make one up. The turn goes on. In
// Codex it fails, unless the feature nonfatal_clock_read_errors is on.
var errClock = errors.New("failed to read current time")

// clock is the turn's clock, the system's if it has none.
func (t Turn) clock() clock.Clock {
	if t.Clock == nil {
		return clock.System{}
	}
	return t.Clock
}

// WithoutClock is ts without the tools of time: for a model whose catalog
// entry does not list them. It goes by what a tool says of itself, not by
// its name: a clock.sleep of someone else's, which says something else,
// stays. ts is not changed. Lesson 68.
func WithoutClock(ts []codexapi.Tool) []codexapi.Tool {
	var out []codexapi.Tool
	for _, t := range ts {
		if t.Type != "namespace" || t.Name != clockNamespace {
			out = append(out, t)
			continue
		}
		var others []codexapi.Tool
		for _, fn := range t.Tools {
			if !ours(fn) {
				others = append(others, fn)
			}
		}
		if len(others) > 0 {
			t.Tools = others
			out = append(out, t)
		}
	}
	return out
}

func ours(fn codexapi.Tool) bool {
	return slices.ContainsFunc([]codexapi.Tool{currTimeSpec, sleepSpec}, func(t codexapi.Tool) bool {
		return fn.Name == t.Name && fn.Description == t.Description
	})
}
