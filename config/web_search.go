package config

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 63: web_search says how far the model may search the web, and
// [tools.web_search] how. They are two keys, as in Codex, so that one can
// be turned off and on, -c web_search=live, and the other stands.

// WebSearchConfig is the [tools.web_search] table, Codex's
// WebSearchToolConfig (protocol/src/config_types.rs). It merges from layer
// to layer key by key, as any table; allowed_domains is one value, and a
// higher layer's replaces it whole. (Codex's may be true or false too, from
// when it was a switch: it does nothing any more.)
type WebSearchConfig struct {
	// ContextSize is how much of what was found the model reads. Not set:
	// the server's default, medium.
	ContextSize string `toml:"context_size" enum:"low,medium,high"`
	// AllowedDomains are the only sites to search, each with its
	// subdomains.
	AllowedDomains []string `toml:"allowed_domains"`
	// Location is about where the user is. Not set: not sent.
	Location struct {
		Country  string `toml:"country"`
		Region   string `toml:"region"`
		City     string `toml:"city"`
		Timezone string `toml:"timezone"`
	} `toml:"location"`
}

// Search is how the model may search: web_search and [tools.web_search]
// together.
func (v Values) Search() websearch.Config {
	t := v.Tools.WebSearch
	return websearch.Config{Mode: websearch.Mode(v.WebSearch), ContextSize: t.ContextSize,
		AllowedDomains: t.AllowedDomains, Location: websearch.Location(t.Location)}
}

// checkWebSearch checks the domains, all that checkEnums does not, and
// says which layer set them: also when web_search is off, so that turning
// it on is not when one learns.
func (s *Stack) checkWebSearch(v Values) error {
	if err := v.Search().Check(); err != nil {
		const key = "tools.web_search.allowed_domains"
		return fmt.Errorf("config: %s = %s%s: %w", key, Format(toAny(v.Tools.WebSearch.AllowedDomains)), s.from(key), err)
	}
	return nil
}
