package model

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/httpclient"
)

// Lesson 15: a request that failed is one of three kinds. Sending it again
// cannot help; or the trouble may pass, so send it again after a wait; or
// the server could not be reached at all, so wait for the network.

// Retry says what to do about a request that failed.
type Retry int

const (
	// Fatal: sending the request again cannot help, it would fail the
	// same way. The request is wrong (400), or the key (401, 403), or the
	// model (404); no quota is left, a spend limit is reached; the
	// conversation is too long for the model; a safety check stopped it
	// (Lesson 36); the reply did end, only not whole (response.incomplete),
	// but for a content filter; the server's certificate is not one
	// trusted; or the turn was stopped.
	Fatal Retry = iota
	// Again: the trouble may pass. A stream that broke off or went quiet,
	// a server error (5xx), a connection that dropped, a rate limit, an
	// error never seen before. Send the request again after a wait.
	Again
	// Offline: the server could not be reached at all: its name did not
	// resolve, nothing answered at its address. Wait for the network.
	Offline
)

func (r Retry) String() string {
	switch r {
	case Again:
		return "again"
	case Offline:
		return "offline"
	}
	return "fatal"
}

// Verdict is what Classify makes of an error.
type Verdict struct {
	Retry Retry
	// At is when the server said to try again (codexapi's RetryAt); zero
	// if it did not say, and the caller picks the wait.
	At time.Time
}

// Classify says what to do about err, an error from Stream or Recv. Codex
// sorts its errors the same way (retry_policy in protocol/src/error.rs):
// a list that is never retried, a few retried only when the server says
// when, and everything else retried with backoff, the errors it has never
// seen among them. A connection that could not be made at all waits for
// the network (the unbounded_connection_retries feature, on by default).
func Classify(err error) Verdict {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return Verdict{} // stopped on purpose, or out of time: not the server's trouble
	}
	if _, long := AsTooLong(err); long {
		return Verdict{} // whoever's words it says it in (Lesson 97)
	}
	if _, un := AsUnreadable(err); un {
		return Verdict{} // it will not open the next time either; Codex sends it again if it comes in the stream (Lesson 103)
	}
	var ae *codexapi.APIError
	if errors.As(err, &ae) {
		return classifyStatus(ae)
	}
	var se *codexapi.StreamError
	if errors.As(err, &se) {
		return classifyStream(se)
	}
	var un *Unsupported
	if errors.As(err, &un) {
		// The request asks for what Chat cannot send over Chat
		// Completions: it never went out, and would not go out next time
		// either. Lesson 31.
		return Verdict{}
	}
	if httpclient.Untrusted(err) {
		// The server's certificate was refused: asked again, it shows the
		// same one. Lesson 29. Codex counts it a connection that failed
		// (reqwest's is_connect), and waits for the network without end.
		return Verdict{}
	}
	if unreachable(err) {
		return Verdict{Retry: Offline}
	}
	// A stream cut short (ErrStreamClosed) or gone quiet (ErrIdleTimeout),
	// a connection that dropped ("Post …: EOF"), an event that did not
	// decode: the server was there, and may do better next time.
	return Verdict{Retry: Again}
}

// fatalCodes say that sending again cannot help, whatever the status. They
// are among the codes Codex never retries (parse_terminal_provider_error
// in codex-api/src/error.rs).
var fatalCodes = map[string]bool{
	"insufficient_quota":       true, // no quota left
	"credit_balance_exhausted": true, // no credit left
	// Lesson 90. Inside a stream, Codex sends the first two again.
	"billing_not_active":                true,
	"organization_usage_limit_exceeded": true, // OpenAI's own limit for a month
	"usage_limit_reached":               true, // a ChatGPT plan's: a type, with no code
	"usage_not_included":                true,
	"api_key_spend_limit_exceeded":      true,
	"project_spend_limit_exceeded":      true,
	"organization_spend_limit_exceeded": true,
	"context_length_exceeded":           true, // the input is too long for the model
	"invalid_prompt":                    true,
	"model_not_found":                   true,
	// Lesson 36: stopped by a safety check. Checked again, the same
	// request is stopped again. Codex never retries them either.
	"cyber_policy":                  true,
	"bio_policy":                    true,
	"content_policy_violation":      true,
	"misalignment_policy_violation": true,
	// Lesson 37: the workspace's own hook said no; and the access program
	// asked for: the model wants another (invalid), takes none of
	// Daybreak's (unsupported), or the account does not have it (not
	// enabled). Sent again, the same request asks the same. Over HTTP
	// these come as a 400 or a 403, never retried anyway; inside the
	// stream, they would be a code never seen, and sent again.
	"inference_hook_denied":      true,
	"invalid_access_program":     true,
	"unsupported_access_program": true,
	"access_program_not_enabled": true,
}

// classifyStatus sorts a reply other than 200 OK.
func classifyStatus(e *codexapi.APIError) Verdict {
	switch {
	case e.NoRetry:
		return Verdict{} // the server said so, whatever else it said (Lesson 90)
	case fatalCodes[e.Code], fatalCodes[e.Type]:
		return Verdict{} // a 429 with no quota left among them
	case tooLarge(e.Code, e.Message):
		return Verdict{} // for any minute there is (Lesson 90)
	case e.StatusCode == 429 || overloaded(e.Code):
		// A rate limit, or a server that is full: wait as long as the
		// server says; if it does not say, give up rather than guess.
		// Codex too retries these only when the server says when
		// (RetryPolicy::ServerDirected); over HTTP it reads only the
		// Retry-After header.
		return asAdvised(e.RetryAt)
	case e.StatusCode >= 500 || e.StatusCode == 408:
		return Verdict{Retry: Again, At: e.RetryAt}
	case websocketCodes[e.Code]:
		return Verdict{Retry: Again, At: e.RetryAt}
	}
	return Verdict{} // 400, 401, 403, 404…: the request, the key or the model is wrong
}

// websocketCodes are the errors of a request over a WebSocket that a new
// connection gets past: the connection's time is up (an hour), or it does
// not remember the reply the request carried on from. Sent again, the
// request goes on a new connection, its input whole (WebSocket.Stream).
// Codex retries both (ApiError::Retryable, codex-api/src/endpoint/
// responses_websocket.rs). Lesson 32.
var websocketCodes = map[string]bool{
	"websocket_connection_limit_reached": true,
	"previous_response_not_found":        true,
}

// classifyStream sorts an error that came inside the stream, after 200 OK.
func classifyStream(e *codexapi.StreamError) Verdict {
	switch {
	case ContentFiltered(e):
		// A content filter stopped the answer: sent again, after the turn
		// has told the model so (engine.ContentFilterGuidance), it is not
		// the same request, and the model may answer another way. Codex
		// retries it with backoff (CodexErrorDetails::ContentFilter).
		return Verdict{Retry: Again}
	case e.Event == "response.incomplete":
		// The reply did end, stopped by max_output_tokens: asked again, it
		// costs as much and stops the same way. Codex does not retry it
		// either (ResponseIncomplete).
		return Verdict{}
	case fatalCodes[e.Code], tooLarge(e.Code, e.Message):
		return Verdict{}
	case overloaded(e.Code):
		return asAdvised(e.RetryAt)
	}
	// A rate limit (with the wait its message names, if it names one), a
	// server error, a code never seen before.
	return Verdict{Retry: Again, At: e.RetryAt}
}

// ContentFiltered reports whether err says a content filter stopped the
// answer the model was writing: the reply ended incomplete, for the reason
// content_filter. Lesson 36.
func ContentFiltered(err error) bool {
	var se *codexapi.StreamError
	return errors.As(err, &se) && se.Event == "response.incomplete" && se.Code == "content_filter"
}

// overloaded reports whether code says the server is too busy: all of
// it, or the part that runs the safety checks (policy_capacity_unavailable,
// Lesson 36). Codex retries both only when the server says when
// (RetryPolicy::ServerDirected).
func overloaded(code string) bool {
	return code == "server_is_overloaded" || code == "policy_capacity_unavailable"
}

// tooLarge reports whether a rate limit refused a request that is larger, all
// by itself, than the limit. Lesson 90.
func tooLarge(code, message string) bool {
	_, _, over := codexapi.OverLimit(message)
	return over && code == "rate_limit_exceeded"
}

// asAdvised retries only when the server said when.
func asAdvised(at time.Time) Verdict {
	if at.IsZero() {
		return Verdict{}
	}
	return Verdict{Retry: Again, At: at}
}

// unreachable reports whether err says the server could not be reached:
// dialing failed, because the name did not resolve or nothing answered
// at the address. A connection that broke later is not that: the server
// was there. Codex tells the two apart the same way
// (TransportError::Connection, from the HTTP client's is_connect).
//
// Through a proxy, the dial is to the proxy: Go wraps its error in one
// whose Op is "proxyconnect". A proxy that cannot be reached is the
// network down too (Lesson 29); one that answered, if only to say no
// (407: no password), is not.
func unreachable(err error) bool {
	var op *net.OpError
	for errors.As(err, &op) {
		if op.Op == "dial" {
			return true
		}
		err = op.Err
	}
	return false
}
