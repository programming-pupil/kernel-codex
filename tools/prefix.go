package tools

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// maxPrefixes is how many bytes the prefixes of all the tools given may
// take together, with the blank line after each. Codex's number.
const maxPrefixes = 256

// WithPrefixes is ts with a prefix in front of the description of each
// tool prefixes names, and a blank line between the two. The rules are
// Codex's (tools/src/functions_namespace_function_prefixes.rs):
//
//   - a prefix is trimmed; an empty one adds nothing;
//   - only tools with no namespace have one, or those of the namespace
//     "functions", which is what the model calls the ones with none;
//   - one for a tool that is not in ts adds nothing and counts for
//     nothing: a catalog serves programs with other tools too;
//   - together they take no more than 256 bytes: every request pays for
//     them, and what needs more belongs in the instructions.
//
// Past that, ts is returned as it is, with the error: all the prefixes or
// none. Which to leave out, only who wrote them knows. ts itself is never
// changed. Lesson 58.
func WithPrefixes(ts []codexapi.Tool, prefixes map[string]string) ([]codexapi.Tool, error) {
	if len(prefixes) == 0 {
		return ts, nil
	}
	out := slices.Clone(ts)
	size := 0
	add := func(t *codexapi.Tool) {
		prefix := strings.TrimSpace(prefixes[t.Name])
		if prefix == "" {
			return
		}
		size += len(prefix) + len("\n\n")
		if t.Description == "" {
			t.Description = prefix
		} else {
			t.Description = prefix + "\n\n" + t.Description
		}
	}
	for i := range out {
		switch t := &out[i]; {
		case t.Type != "namespace":
			add(t)
		case t.Name == "functions":
			t.Tools = slices.Clone(t.Tools)
			for j := range t.Tools {
				add(&t.Tools[j])
			}
		}
	}
	if size > maxPrefixes {
		return ts, fmt.Errorf("the prefixes for the tools' descriptions take %d bytes, more than %d", size, maxPrefixes)
	}
	return out, nil
}
