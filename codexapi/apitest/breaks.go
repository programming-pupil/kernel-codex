package apitest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Breaks says of each request to Responses that came, from the second on,
// where it stops being what the one before it was, as the server's prompt
// cache sees it: "" if the input starts with all of the other's, and the
// rest of the body is the same, byte for byte. Otherwise the fields that
// are not, and the first item of the input that is not, by its place:
// "reasoning", "prompt_cache_key, input[0]". Who asks is not looked at
// (client_metadata), nor under which program (access_programs).
//
// It reads the bodies as they came, and nothing of what kcodex thinks it
// sent: a map written in another order, a number in another form are the
// same to the program, and not to the cache. Codex's tests hold its
// requests to the same (core/tests/suite/prompt_caching.rs). Lesson 77.
func (s *Server) Breaks() []string {
	var out []string
	var last map[string]json.RawMessage
	for _, r := range s.Requests() {
		if r.Body == nil || r.Chat != nil {
			continue
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(r.Body, &body); err != nil {
			s.t.Errorf("apitest: a body that is no JSON object: %v", err)
			continue
		}
		if last != nil {
			out = append(out, breaks(last, body))
		}
		last = body
	}
	return out
}

func breaks(a, b map[string]json.RawMessage) string {
	var where []string
	for name := range b {
		if _, ok := a[name]; !ok {
			where = append(where, name)
		}
	}
	for name, was := range a {
		if is, ok := b[name]; !ok || !bytes.Equal(was, is) {
			where = append(where, name)
		}
	}
	where = slices.DeleteFunc(where, func(name string) bool {
		return name == "input" || name == "client_metadata" || name == "access_programs"
	})
	slices.Sort(where)
	var x, y []json.RawMessage
	_, _ = json.Unmarshal(a["input"], &x), json.Unmarshal(b["input"], &y)
	for i := range x {
		if i == len(y) || !bytes.Equal(x[i], y[i]) {
			where = append(where, fmt.Sprintf("input[%d]", i))
			break
		}
	}
	return strings.Join(where, ", ")
}
