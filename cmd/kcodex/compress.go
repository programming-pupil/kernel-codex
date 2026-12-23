package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/programming-pupil/kernel-codex/rollout"
)

// startCompression compresses, in the background, the cold session files
// of the sessions folder dir (rollout.Compress), while exec runs: with
// the feature local_thread_store_compression on (Lesson 43). stop asks it
// to stop, between two files, and waits for it: exec ends no later than
// the file it is on. What a run leaves, the next exec goes on with.
// Another kcodex compressing meanwhile is no error: one is enough. Codex
// starts its worker the same way as it builds its thread store
// (thread_store_builder.rs: spawn_rollout_compression_worker), and keeps
// a note of its last run in the Codex home, so that it runs at most once
// every six hours; kcodex runs it at each start, and walks the folder
// each time.
func startCompression(dir string, stderr io.Writer) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var rep rollout.CompressReport
	var err error
	go func() {
		defer close(done)
		rep, err = rollout.Compress(ctx, dir, rollout.CompressOptions{})
	}()
	return func() {
		cancel()
		<-done
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, rollout.ErrMaintenance) {
			fmt.Fprintln(stderr, "kcodex: warning: compressing the cold sessions:", err)
		}
		if rep.Failed > 0 {
			fmt.Fprintf(stderr, "kcodex: warning: could not compress %d cold session file(s): %v\n", rep.Failed, rep.Errors[0])
		}
	}
}
