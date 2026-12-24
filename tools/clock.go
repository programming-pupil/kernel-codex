package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
	return Namespaced(clockNamespace, clockDescription, Parallel(currTime{}))[0]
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
	return fn.Name == currTimeSpec.Name && fn.Description == currTimeSpec.Description
}
