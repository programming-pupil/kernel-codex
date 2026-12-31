package model_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
)

// TestElsewhere: which errors are worth asking another model after.
func TestElsewhere(t *testing.T) {
	status := func(n int, code string) error { return &codexapi.APIError{StatusCode: n, Code: code} }
	stream := func(code string) error { return &codexapi.StreamError{Event: "response.failed", Code: code} }
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"no such model", status(404, "model_not_found"), true},
		{"a gateway without it", status(400, ""), true},
		{"the key may not use it", status(403, ""), true},
		{"too many requests, of this model", status(429, "rate_limit_exceeded"), true},
		{"the server is full", stream("server_is_overloaded"), true},
		{"it breaks each time", status(500, ""), true},
		{"the reply is cut off each time", model.ErrStreamClosed, true},
		{"it takes no request that long", stream("context_length_exceeded"), true},
		{"it wants another access program", status(400, "invalid_access_program"), true},
		{"it takes no custom tools", &model.Unsupported{}, true},
		{"no summary came", errors.New("it called exec_command"), true},
		{"the user stopped it", fmt.Errorf("post: %w", context.Canceled), false},
		{"a safety check", status(400, "content_policy_violation"), false},
		{"a safety check, within the reply", stream("cyber_policy"), false},
		{"the prompt was flagged", status(400, "invalid_prompt"), false},
		{"a filter stopped the reply", &codexapi.StreamError{Event: "response.incomplete", Code: "content_filter"}, false},
		{"the workspace's hook", status(403, "inference_hook_denied"), false},
		{"no money", status(429, "insufficient_quota"), false},
		{"a limit on what may be spent", status(429, "project_spend_limit_exceeded"), false},
		{"the key is wrong", status(401, ""), false},
		{"nobody there", &net.OpError{Op: "dial", Err: errors.New("no route to host")}, false},
	} {
		if got := model.Elsewhere(tt.err); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
		if got := model.Elsewhere(fmt.Errorf("the summary: %w", tt.err)); got != tt.want {
			t.Errorf("%s, wrapped: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestOtherwise: after which errors the same model may be asked for the same in another
// way. All that Elsewhere says no to is no here, too. Lesson 102.
func TestOtherwise(t *testing.T) {
	status := func(n int, code string) error { return &codexapi.APIError{StatusCode: n, Code: code} }
	stream := func(code string) error { return &codexapi.StreamError{Event: "response.failed", Code: code} }
	for _, tt := range []struct {
		name string
		err  error
		want bool
	}{
		{"it does not know the item", status(400, "invalid_value"), true},
		{"there is no such address", status(404, ""), true},
		{"it breaks each time", status(500, ""), true},
		{"within the reply", stream("server_error"), true},
		{"the reply is cut off each time", model.ErrStreamClosed, true},
		{"it is too long", status(400, "context_length_exceeded"), true},
		{"it is too long, within the reply", stream("context_length_exceeded"), true},
		{"it takes no such item", &model.Unsupported{}, true},
		{"no such model", status(404, "model_not_found"), false},
		{"the key may not use it", status(403, ""), false},
		{"to be paid first", status(402, ""), false},
		{"too many requests", status(429, "rate_limit_exceeded"), false},
		{"too many requests, within the reply", stream("rate_limit_exceeded"), false},
		{"the server is full", status(503, "server_is_overloaded"), false},
		{"the server is full, within the reply", stream("server_is_overloaded"), false},
		{"it wants another access program", status(400, "invalid_access_program"), false},
		{"a safety check", status(400, "content_policy_violation"), false},
		{"no money", status(429, "insufficient_quota"), false},
		{"the user stopped it", fmt.Errorf("post: %w", context.Canceled), false},
		{"nobody there", &net.OpError{Op: "dial", Err: errors.New("no route to host")}, false},
	} {
		if got := model.Otherwise(tt.err); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
		if got := model.Otherwise(fmt.Errorf("it failed: %w", tt.err)); got != tt.want {
			t.Errorf("%s, wrapped: %v, want %v", tt.name, got, tt.want)
		}
	}
}
