package models

import (
	"fmt"
	"strings"
)

// Find returns the entry for the model called name: the entry whose slug
// is the longest prefix of name, so that gpt-6-luna-2026-11-01 finds
// gpt-6-luna; failing that, for a name with one namespace in front
// (custom/gpt-6-luna, as a gateway may call it), the entry for the rest.
// The entry is a copy, with name for its slug: name is what requests
// send. Codex's find_model_from_candidates, then construct_model_info.
//
// A prefix may match a model it should not: gpt-6-luna-mini, were there
// one, finds gpt-6-luna until the catalog has an entry of its own for it.
func (c Catalog) Find(name string) (Info, bool) {
	m, ok := c.longestPrefix(name)
	if !ok {
		m, ok = c.namespaced(name)
	}
	if !ok {
		return Info{}, false
	}
	m = m.clone()
	m.Slug = name
	return m, true
}

func (c Catalog) longestPrefix(name string) (Info, bool) {
	best := -1
	for i, m := range c.Models {
		if strings.HasPrefix(name, m.Slug) && (best < 0 || len(m.Slug) > len(c.Models[best].Slug)) {
			best = i
		}
	}
	if best < 0 {
		return Info{}, false
	}
	return c.Models[best], true
}

// namespaced finds name less its namespace: one segment before a /, made
// of letters, digits, _ and - only, as a provider's id is. Two segments,
// or anything else before the /, find nothing: such a name is no
// namespace, and matching it would be a guess.
func (c Catalog) namespaced(name string) (Info, bool) {
	ns, rest, ok := strings.Cut(name, "/")
	if !ok || ns == "" || strings.Contains(rest, "/") {
		return Info{}, false
	}
	for _, r := range ns {
		plain := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
		if !plain {
			return Info{}, false
		}
	}
	return c.longestPrefix(rest)
}

// Fallback is the entry for a model no catalog knows: a window of 272000
// tokens, tool output cut at 10000 bytes, no reasoning efforts to pick
// from. Enough to run with, not to run well: whoever uses it should say
// so. Codex's model_info_from_slug.
func Fallback(name string) Info {
	return Info{
		Slug:                              name,
		DisplayName:                       name,
		Visibility:                        "none",
		Priority:                          99,
		SupportedInAPI:                    true,
		ContextWindow:                     272_000,
		MaxContextWindow:                  272_000,
		EffectiveContextWindowPercent:     95,
		TruncationPolicy:                  TruncationPolicy{Bytes, 10_000},
		SupportsReasoningSummaryParameter: true,
		DefaultReasoningSummary:           "auto",
		InputModalities:                   []string{"text", "image"},
		ShellType:                         ShellUnifiedExec,
		Origin:                            Synthetic,
	}
}

// FallbackWarning is what to tell the user of a model that runs with
// Fallback's entry, in Codex's words.
func FallbackWarning(name string) string {
	return fmt.Sprintf("Model metadata for `%s` not found. Defaulting to fallback metadata; "+
		"this can degrade performance and cause issues.", name)
}

// Lookup is the entry for the model called name, out of c, whose entries
// came from origin; or Fallback's if c has none. It never fails: a model
// kcodex knows nothing about may still answer, and a warning is better
// than refusing it (the Origin of the entry says Synthetic).
func (c Catalog) Lookup(name string, origin Origin) Info {
	m, ok := c.Find(name)
	if !ok {
		return Fallback(name)
	}
	m.Origin = origin
	return m
}
