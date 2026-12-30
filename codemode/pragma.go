package codemode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Lesson 72: a script is text, not JSON with fields. What its writer wants of
// whoever runs it goes in a comment on the first line.

// Asked is what a script asks for in its first line. nil: it does not say.
type Asked struct {
	YieldTimeMS     *uint64 `json:"yield_time_ms"`     // how long to wait for it
	MaxOutputTokens *uint   `json:"max_output_tokens"` // how much of what it shows to read
}

// maxSafe is the greatest whole number JavaScript is sure of.
const maxSafe = 1<<53 - 1

// Pragma is what such a line starts with.
const Pragma = "// @exec:"

// ReadPragma reads the first line of a script, if it is a comment that
// starts "// @exec:", and what follows is a JSON object of the two fields.
// Without such a line, it asks for nothing. The line stays in the script,
// for the lines of its errors to be the ones its writer counts.
//
// Anything else there is an error, and the script should not run: a field
// misspelt would have it wait ten seconds where two minutes were asked for,
// and nobody would know. The rules, and the words, are Codex's
// (parse_exec_source, code-mode-protocol/src/description.rs).
func ReadPragma(src string) (Asked, error) {
	var a Asked
	first, rest, _ := strings.Cut(src, "\n")
	said, ok := strings.CutPrefix(strings.TrimSpace(first), Pragma)
	if !ok {
		return a, nil
	}
	if strings.TrimSpace(rest) == "" {
		return a, errors.New("exec pragma must be followed by JavaScript source on subsequent lines")
	}
	const fields = "supported fields `yield_time_ms` and `max_output_tokens`"
	var given map[string]json.RawMessage
	if err := json.Unmarshal([]byte(said), &given); err != nil || given == nil {
		return a, fmt.Errorf("exec pragma must be a JSON object with %s: // @exec: {\"yield_time_ms\": 10000, \"max_output_tokens\": 1000}", fields)
	}
	for name := range given {
		if name != "yield_time_ms" && name != "max_output_tokens" {
			return a, fmt.Errorf("exec pragma only supports `yield_time_ms` and `max_output_tokens`; got `%s`", name)
		}
	}
	d := json.NewDecoder(bytes.NewReader([]byte(said)))
	if err := d.Decode(&a); err != nil || a.YieldTimeMS != nil && *a.YieldTimeMS > maxSafe || a.MaxOutputTokens != nil && *a.MaxOutputTokens > maxSafe {
		return Asked{}, errors.New("exec pragma fields `yield_time_ms` and `max_output_tokens` must be non-negative safe integers")
	}
	return a, nil
}
