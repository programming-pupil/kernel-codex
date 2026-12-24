// Package websearch says how the model may search the web with the tool
// the server runs (codexapi.HostedWebSearch): not at all, in what the
// server has kept of the web, or in the web as it is now; which sites, how
// much of what it finds, and where the user is. The config sets it
// (web_search and [tools.web_search]), an admin may allow less, the
// facade puts the tool in the requests. Lesson 63.
//
// Lesson 64 adds the same for a search kcodex asks for itself
// (codexapi.Client.Search): Settings, and Allows, for what the server
// does not hold the model to.
//
// Codex's are WebSearchMode and WebSearchConfig
// (protocol/src/config_types.rs).
package websearch

import (
	"fmt"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Mode is how far the search goes. Codex's WebSearchMode.
type Mode string

const (
	// Disabled: the model has no such tool. The default.
	//
	// Codex's is Cached. kcodex is run with an API key: each search is
	// paid for, on top of the tokens; the tool alone, not used, was seen
	// to add over 4,000 tokens to a request; and what a page says goes to
	// the model. So the user turns it on.
	Disabled Mode = "disabled"
	// Cached searches what the server has kept of the web: no page is
	// fetched for this request, so none learns of it, and what a page
	// says may be old.
	Cached Mode = "cached"
	// Indexed fetches pages as they are now, but only those the server
	// has in its index: not an address somebody made up a moment ago.
	Indexed Mode = "indexed"
	// Live fetches any page, as it is now.
	Live Mode = "live"
)

// Modes are the modes there are.
var Modes = []Mode{Disabled, Cached, Indexed, Live}

// ContextSizes are the values of Config.ContextSize.
var ContextSizes = []string{"low", "medium", "high"}

// maxDomains is how many domains the API takes.
const maxDomains = 100

// Config is how the model may search. The zero Config: it may not.
type Config struct {
	// Mode: "" is Disabled.
	Mode Mode
	// ContextSize is how much of what was found the model reads: "low",
	// "medium", "high". "": the server's default, medium.
	ContextSize string
	// AllowedDomains are the only sites to search, each with its
	// subdomains: "sqlite.org". None: any site.
	AllowedDomains []string
	// Location is about where the user is. The zero Location is not sent,
	// and the server was seen to take the US.
	Location Location
}

// Location is about where the user is: the model is told, and the search
// goes by it. Every field may be "".
type Location struct {
	Country  string // two letters: "NZ"
	Region   string
	City     string
	Timezone string // "Pacific/Auckland"
}

// On says whether the model may search.
func (c Config) On() bool { return c.Mode != "" && c.Mode != Disabled }

// Check says what is wrong with c, if anything.
func (c Config) Check() error {
	if c.Mode != "" && !slices.Contains(Modes, c.Mode) {
		return fmt.Errorf("mode %q: want one of %s", c.Mode, join(Modes))
	}
	if c.ContextSize != "" && !slices.Contains(ContextSizes, c.ContextSize) {
		return fmt.Errorf("context size %q: want one of %s", c.ContextSize, strings.Join(ContextSizes, ", "))
	}
	if n := len(c.AllowedDomains); n > maxDomains {
		return fmt.Errorf("%d allowed domains: the API takes %d", n, maxDomains)
	}
	for _, d := range c.AllowedDomains {
		// "https://sqlite.org/" is what one copies from a browser. A
		// search that allows no real domain finds nothing, and says
		// nothing of why.
		if d == "" || strings.ContainsAny(d, "/: ") {
			return fmt.Errorf("allowed domain %q: want a domain alone, such as sqlite.org", d)
		}
	}
	return nil
}

// Tool is the tool as a request has it, false if the model may not search.
func (c Config) Tool() (codexapi.Tool, bool) {
	if !c.On() {
		return codexapi.Tool{}, false
	}
	external := c.Mode != Cached
	ws := codexapi.WebSearch{ExternalWebAccess: &external, SearchContextSize: c.ContextSize}
	if c.Mode == Indexed {
		yes := true
		ws.IndexedWebAccess = &yes
	}
	if len(c.AllowedDomains) > 0 {
		ws.Filters = &codexapi.WebSearchFilters{AllowedDomains: slices.Clone(c.AllowedDomains)}
	}
	if l := c.Location; l != (Location{}) {
		ws.UserLocation = &codexapi.UserLocation{Type: "approximate", Country: l.Country, Region: l.Region,
			City: l.City, Timezone: l.Timezone}
	}
	return codexapi.HostedWebSearch(ws), true
}

// Within is the mode in force when the user wants m and only allowed may
// be had: m, if it is one of them; else the first there is of Cached,
// Indexed and Live, in Codex's order; else Disabled, which may always be
// had. So a user who wants Live, and may not, still gets a search if there
// is one to get. No mode set is no search, whatever is allowed.
func (m Mode) Within(allowed []Mode) Mode {
	if m == "" || m == Disabled || slices.Contains(allowed, m) {
		return m
	}
	for _, other := range []Mode{Cached, Indexed, Live} {
		if slices.Contains(allowed, other) {
			return other
		}
	}
	return Disabled
}

// Describe says for a person what the server did in a web_search_call
// item: what it looked for, which page it opened. "" if the item does not
// say: it has only started, or did something kcodex does not know. Codex's
// web_search_action_detail (core/src/web_search.rs).
func Describe(it codexapi.Item) string {
	a := it.WebSearchAction()
	switch a.Type {
	case codexapi.ActionSearch:
		q := a.Query
		if q == "" && len(a.Queries) > 0 {
			q = a.Queries[0]
		}
		if n := len(a.Queries) - 1; n > 0 && q != "" {
			q += fmt.Sprintf(" (+%d more)", n)
		}
		return q
	case codexapi.ActionOpenPage:
		return a.URL
	case codexapi.ActionFindInPage:
		switch {
		case a.Pattern == "":
			return a.URL
		case a.URL == "":
			return fmt.Sprintf("'%s'", a.Pattern)
		}
		return fmt.Sprintf("'%s' in %s", a.Pattern, a.URL)
	}
	return ""
}

func join(modes []Mode) string {
	s := make([]string, len(modes))
	for i, m := range modes {
		s[i] = string(m)
	}
	return strings.Join(s, ", ")
}
