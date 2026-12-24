package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 65: tool_search, for kcodex exec and kcodex debug.

// searchedFor is what call it, a tool_search_call, looks for, in the
// model's words, on one line; its arguments, if they are not what the
// tool asks for.
func searchedFor(it codexapi.Item) string {
	var args struct{ Query string }
	if json.Unmarshal([]byte(it.Arguments), &args) != nil || strings.TrimSpace(args.Query) == "" {
		return strings.Join(strings.Fields(harmless(it.Arguments)), " ")
	}
	return fmt.Sprintf("%q", strings.Join(strings.Fields(harmless(args.Query)), " "))
}
