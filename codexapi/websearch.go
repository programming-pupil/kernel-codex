package codexapi

import "encoding/json"

// Lesson 63: a tool the server runs. Every tool so far was kcodex's: the
// model asks with a call, kcodex runs it and sends the result back, in one
// more request. web_search is the server's: it searches while it writes
// the reply, the model reads what was found, and the answer comes in the
// same reply. kcodex sees that there was a search, and for what; what was
// found, it never sees.

// WebSearchTool is the type of the tool, and its name in kcodex's lists.
const WebSearchTool = "web_search"

// WebSearch is how the server is to search: the fields of the web_search
// tool. A field left out leaves it to the server. Codex's
// ToolSpec::WebSearch (tools/src/tool_spec.rs), which can ask for pictures
// too (search_content_types).
type WebSearch struct {
	// ExternalWebAccess says whether pages may be fetched as they are
	// now; false: only what the server has of them. Left out, the server
	// takes true.
	ExternalWebAccess *bool `json:"external_web_access,omitempty"`
	// IndexedWebAccess, true, keeps the fetches to the pages the server
	// has in its index.
	IndexedWebAccess *bool `json:"indexed_web_access,omitempty"`
	// Filters keep the search to some sites.
	Filters *WebSearchFilters `json:"filters,omitempty"`
	// UserLocation is about where the user is: what is near, which
	// language, what time it is. Left out, the server takes the US.
	UserLocation *UserLocation `json:"user_location,omitempty"`
	// SearchContextSize is how much of what was found the model reads:
	// "low", "medium" (the server's default), "high".
	SearchContextSize string `json:"search_context_size,omitempty"`
}

// WebSearchFilters are the sites to search, by domain, the subdomains of
// each with it: "sqlite.org", without https://.
type WebSearchFilters struct {
	AllowedDomains []string `json:"allowed_domains,omitempty"`
}

// UserLocation is about where the user is; every field may be left out.
type UserLocation struct {
	Type     string `json:"type"`              // "approximate"
	Country  string `json:"country,omitempty"` // two letters: "NZ"
	Region   string `json:"region,omitempty"`
	City     string `json:"city,omitempty"`
	Timezone string `json:"timezone,omitempty"` // "Pacific/Auckland"
}

// HostedWebSearch returns the web_search tool, set as ws says.
func HostedWebSearch(ws WebSearch) Tool {
	return Tool{Type: WebSearchTool, Name: WebSearchTool, WebSearch: &ws}
}

// Hosted says whether the server runs t: no call of it ever comes to the
// program, and no result goes back.
func (t Tool) Hosted() bool { return t.Type == WebSearchTool }

// marshalHosted is t as a request has it: its type and its settings, no
// name, no description, no parameters. The model has been taught it.
func (t Tool) marshalHosted() ([]byte, error) {
	var ws WebSearch
	if t.WebSearch != nil {
		ws = *t.WebSearch
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		WebSearch
	}{t.Type, ws})
}

// UnmarshalJSON reads a tool back from a request, as the fake servers do.
func (t *Tool) UnmarshalJSON(b []byte) error {
	type plain Tool // the same fields, without this method
	if err := json.Unmarshal(b, (*plain)(t)); err != nil {
		return err
	}
	if t.Type == ToolSearchTool { // Lesson 65: its type is all the name it has
		t.Name = t.Type
	}
	if !t.Hosted() {
		return nil
	}
	t.Name, t.WebSearch = t.Type, new(WebSearch)
	return json.Unmarshal(b, t.WebSearch)
}

// The kinds of a WebSearchAction.
const (
	ActionSearch     = "search"       // looked for Query, and Queries
	ActionOpenPage   = "open_page"    // opened URL
	ActionFindInPage = "find_in_page" // looked for Pattern in the page at URL
)

// WebSearchAction is what the server did in one "web_search_call" item.
// It says nothing of what came of it: a page that could not be opened
// was seen to come back as "completed" all the same. Codex's
// WebSearchAction (protocol/src/models.rs).
type WebSearchAction struct {
	Type    string   `json:"type"`
	Query   string   `json:"query"`
	Queries []string `json:"queries"` // all of them, Query with them
	URL     string   `json:"url"`
	Pattern string   `json:"pattern"`
}

// WebSearchAction reads the item's Action. The zero one, if there is none
// yet (the item has only started) or kcodex cannot read it.
func (it Item) WebSearchAction() WebSearchAction {
	var a WebSearchAction
	if json.Unmarshal(it.Action, &a) != nil {
		return WebSearchAction{}
	}
	return a
}
