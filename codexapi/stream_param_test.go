package codexapi

import (
	"errors"
	"testing"
)

// TestStreamErrorParam: which part of the request it is about, whichever way the server says it.
// Lesson 108.
func TestStreamErrorParam(t *testing.T) {
	for _, ev := range []string{
		`{"type":"error","code":"invalid_value","message":"no","param":"input[2]"}`,
		`{"type":"error","error":{"code":"invalid_value","message":"no","param":"input[2]"}}`,
	} {
		_, err := decodeEvent(ev)
		var se *StreamError
		if !errors.As(err, &se) || se.Param != "input[2]" {
			t.Errorf("%s: %+v", ev, err)
		}
	}
}
