package codemode

import (
	"context"
	"fmt"
	"testing"
)

// TestOverJustThen: a script that got to its end as it was stopped got to
// its end. Both are there when outcome looks, and select takes either.
func TestOverJustThen(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	for range 100 {
		done := make(chan error, 1)
		done <- nil
		if err := (&run{ctx: ctx}).outcome(done); err != nil {
			t.Fatalf("stopped (%v), and it was over", err)
		}
	}
}

// TestStoresNothingOnceOver: a script that was stopped while it was in some
// function of the language's stores nothing when it comes back from it. Its
// outcome is told by then, and does not have it. Lesson 73.
func TestStoresNothingOnceOver(t *testing.T) {
	r := &run{kept: new(Store)}
	r.put("before", "1")
	r.end(context.Canceled)
	r.put("after", "1")
	out, _ := (&Cell{r: r}).Take()
	if got := fmt.Sprint(out.Stored, r.kept.List()); got != `["before" (1 B)] ["before" (1 B)]` {
		t.Errorf("told and there: %s", got)
	}
}
