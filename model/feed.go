package model

import "github.com/programming-pupil/kernel-codex/codexapi"

// Lesson 13: a goroutine of its own reads the stream, so the turn can do
// other things while the reply comes in.

// Received is one thing read off a stream: an event, or the error that
// ended the stream (io.EOF once it is read to the end).
type Received struct {
	Event codexapi.Event
	Err   error
}

// feedBuffer is how many events Feed reads ahead of its reader. Codex's
// channel holds 1600 (codex-api/src/sse/responses.rs).
const feedBuffer = 64

// Feed reads s in a goroutine of its own and hands over what it reads on
// the channel it returns, in order: each event, then the error that ended
// the stream. Then it closes s and the channel.
//
// Why: Lesson 5's EventStream reads only when Recv is called, and its idle
// clock runs from one event to the next. A reader busy between two calls
// to Recv makes the stream look idle though the server is sending: the
// clock measures the reader, not the server. Feed keeps reading whatever
// its reader is doing, up to feedBuffer events ahead, so the clock measures
// the server again; and its reader can wait for the next event in a
// select, next to other things. Codex reads the same way: process_sse runs
// in a task of its own and sends what it reads down a channel.
//
// Closing stop says nobody reads the channel any more: Feed hands over
// nothing more, closes s and returns. A Recv waiting on the connection
// returns only when the stream's context ends, so whoever closes stop
// cancels that context too.
func Feed(s Stream, stop <-chan struct{}) <-chan Received {
	ch := make(chan Received, feedBuffer)
	go func() {
		defer close(ch)
		defer s.Close()
		for {
			ev, err := s.Recv()
			select {
			case ch <- Received{Event: ev, Err: err}:
			case <-stop:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}
