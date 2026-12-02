package kcodex_test

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// With unbounded_connection_retries off, a server that cannot be reached
// is one more failure that may pass: the facade retries five times, after
// 0.2s, 0.4s… as for a 500, then gives up, where it would wait for the
// network on and on (TestWaitForNetworkDefault). Lesson 19.
func TestOfflineCountsWithoutUnboundedRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var at []time.Time
		down := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		a, err := kcodex.New(kcodex.Config{
			Model: stamps(t, &at, func(int) modeltest.Reply { return modeltest.Fail(down) }), ModelName: "fake",
			Features: map[string]bool{"unbounded_connection_retries": false},
		})
		if err != nil {
			t.Fatal(err)
		}
		s := a.Start(context.Background())
		defer func() { _ = s.Close() }()
		start := time.Now()
		_, err = s.Run(context.Background(), "在吗", nil)
		var oe *net.OpError
		if !errors.As(err, &oe) || len(at) != 1+kcodex.DefaultMaxRetries {
			t.Fatalf("err = %v after %d requests", err, len(at))
		}
		if d := time.Since(start); d < 5*time.Second || d > 7*time.Second {
			t.Errorf("the turn took %v of fake time, want about 6.2s", d)
		}
	})
}
