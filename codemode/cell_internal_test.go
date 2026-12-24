package codemode

import (
	"context"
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
