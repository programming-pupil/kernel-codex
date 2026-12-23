package model

import (
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestClassifyAccessProgram: stopped by the workspace's inference hook, or
// for the access program asked for, a request is not sent again: inside
// the stream as over HTTP. Codex never retries these either. Lesson 37.
func TestClassifyAccessProgram(t *testing.T) {
	for _, code := range []string{"inference_hook_denied", "invalid_access_program",
		"unsupported_access_program", "access_program_not_enabled"} {
		for _, err := range []error{
			&codexapi.StreamError{Event: "response.failed", Code: code},
			&codexapi.StreamError{Event: "error", Code: code},
			&codexapi.APIError{StatusCode: 400, Code: code},
			&codexapi.APIError{StatusCode: 403, Code: code},
		} {
			if got := Classify(err); got != (Verdict{}) {
				t.Errorf("%T %s: Classify = %+v, want no retry", err, code, got)
			}
		}
	}
}
