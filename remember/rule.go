package remember

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/programming-pupil/kernel-codex/execpolicy"
)

// Rule is the rule that words, and whatever follows them, runs.
func Rule(words []string) *execpolicy.Rule {
	r := &execpolicy.Rule{Decision: execpolicy.Allow}
	for _, w := range words {
		r.Pattern = append(r.Pattern, []string{w})
	}
	return r
}

// Text is Rule as it stands in a file.
func Text(words []string) string {
	all := make([]string, len(words))
	for i, w := range words {
		all[i] = strconv.Quote(w) // there is nothing in them that is not to be seen: Cut
	}
	return fmt.Sprintf("prefix_rule([%s], decision = \"allow\")", strings.Join(all, ", "))
}

// Line is words as one would write them in a shell.
func Line(words []string) string { return execpolicy.Words(words) }
