package model

import (
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestClassifyPolicy: a request a safety check stopped is not sent again,
// whether the stop came as a status or inside the stream. The part of the
// server that runs the checks being too busy is retried only when the
// server says when, as a server that is full is. An answer a content
// filter stopped is sent again (the engine tells the model first). Lesson
// 36.
func TestClassifyPolicy(t *testing.T) {
	at := time.Now().Add(3 * time.Second)
	status := func(code int, errCode string, retryAt time.Time) error {
		return &codexapi.APIError{StatusCode: code, Code: errCode, Message: "…", RetryAt: retryAt}
	}
	stream := func(event, code string, retryAt time.Time) error {
		return &codexapi.StreamError{Event: event, Code: code, Message: "…", RetryAt: retryAt}
	}
	tests := []struct {
		name string
		err  error
		want Verdict
	}{
		{"failed: cyber_policy", stream("response.failed", "cyber_policy", time.Time{}), Verdict{}},
		{"error: cyber_policy", stream("error", "cyber_policy", time.Time{}), Verdict{}},
		{"failed: bio_policy", stream("response.failed", "bio_policy", time.Time{}), Verdict{}},
		{"failed: content_policy_violation", stream("response.failed", "content_policy_violation", time.Time{}), Verdict{}},
		{"failed: misalignment_policy_violation", stream("response.failed", "misalignment_policy_violation", time.Time{}), Verdict{}},
		{"400 cyber_policy", status(400, "cyber_policy", time.Time{}), Verdict{}},
		{"failed: cyber_policy, with a wait", stream("response.failed", "cyber_policy", at), Verdict{}},

		{"503 policy capacity", status(503, "policy_capacity_unavailable", time.Time{}), Verdict{}},
		{"503 policy capacity, Retry-After", status(503, "policy_capacity_unavailable", at), Verdict{Retry: Again, At: at}},
		{"failed: policy capacity", stream("response.failed", "policy_capacity_unavailable", time.Time{}), Verdict{}},
		{"failed: policy capacity, with a wait", stream("response.failed", "policy_capacity_unavailable", at), Verdict{Retry: Again, At: at}},

		{"incomplete: content_filter", stream("response.incomplete", "content_filter", time.Time{}), Verdict{Retry: Again}},
		{"incomplete: max_output_tokens", stream("response.incomplete", "max_output_tokens", time.Time{}), Verdict{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.err); got != tt.want {
				t.Errorf("Classify = %+v, want %+v", got, tt.want)
			}
		})
	}
}
