package codexapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

// Lesson 64: a search kcodex asks for itself. Lesson 63's web_search runs
// inside the request for the model, and what it finds is seen by nobody
// else. Here the search is a request of its own, to the same server:
// POST /alpha/search, commands in, text out. The text is a tool's result
// like any other: it goes into the history, and it is still there in the
// next turn.

// SearchRequest is one request to search the web, or to read in it.
// Codex's SearchRequest (codex-api/src/search.rs), without its reasoning,
// which Codex never sets.
type SearchRequest struct {
	// ID is whose references these are. The reply names what it found
	// ("turn0search0"), and a later request opens a page by that name; the
	// server keeps the names by ID, and under another ID they are nobody's.
	ID string `json:"id"`
	// Model is the model the text is for.
	Model string `json:"model"`
	// Input is the tail of the conversation the search is part of, if the
	// server is to know it.
	Input []Item `json:"input,omitempty"`
	// Commands are what to do.
	Commands SearchCommands `json:"commands"`
	// Settings are how to do it: the user's, not the model's.
	Settings SearchSettings `json:"settings"`
	// MaxOutputTokens is the most text to send back. The server was seen
	// to count four characters as one token, and to end a text it cuts
	// with "...".
	MaxOutputTokens int64 `json:"max_output_tokens,omitempty"`

	// Header is sent with this request only, as ResponsesRequest's.
	Header http.Header `json:"-"`
}

// SearchCommands are what one request does, as the model writes them: the
// arguments of the tool web.run. One request may do several things at
// once. Codex's SearchCommands, without literature_search_query, which
// only some models have.
type SearchCommands struct {
	SearchQuery []SearchQuery  `json:"search_query,omitempty"`
	ImageQuery  []SearchQuery  `json:"image_query,omitempty"`
	Open        []OpenPage     `json:"open,omitempty"`
	Click       []ClickLink    `json:"click,omitempty"`
	Find        []FindInPage   `json:"find,omitempty"`
	Screenshot  []ScreenshotOf `json:"screenshot,omitempty"`
	Finance     []Quote        `json:"finance,omitempty"`
	Weather     []Forecast     `json:"weather,omitempty"`
	Sports      []Games        `json:"sports,omitempty"`
	Time        []TimeAt       `json:"time,omitempty"`
	// ResponseLength is "short", "medium" or "long".
	ResponseLength string `json:"response_length,omitempty"`
}

// SearchQuery is one thing to look for.
type SearchQuery struct {
	Q       string   `json:"q"`
	Recency int      `json:"recency,omitempty"` // only the last so many days
	Domains []string `json:"domains,omitempty"` // only these sites
}

// OpenPage opens a page: RefID is a reference the server gave, or a URL.
type OpenPage struct {
	RefID  string `json:"ref_id"`
	LineNo *int   `json:"lineno,omitempty"` // the line to begin at
}

// ClickLink opens link number ID of a page opened before.
type ClickLink struct {
	RefID string `json:"ref_id"`
	ID    int    `json:"id"`
}

// FindInPage opens a page where Pattern first is.
type FindInPage struct {
	RefID   string `json:"ref_id"`
	Pattern string `json:"pattern"`
}

// ScreenshotOf shows a page of a PDF, the first one 0.
type ScreenshotOf struct {
	RefID  string `json:"ref_id"`
	PageNo int    `json:"pageno"`
}

// Quote is a price to look up.
type Quote struct {
	Ticker string `json:"ticker"`
	Type   string `json:"type"` // "equity", "fund", "crypto", "index"
	// Market is a country, or "OTC"; "" says something too: a crypto's.
	Market *string `json:"market,omitempty"`
}

// Forecast is the weather to look up.
type Forecast struct {
	Location string `json:"location"`
	Start    string `json:"start,omitempty"`
	Duration int    `json:"duration,omitempty"`
}

// Games are a league's games, or its table, to look up.
type Games struct {
	Tool     string `json:"tool,omitempty"`
	Fn       string `json:"fn"`
	League   string `json:"league"`
	Team     string `json:"team,omitempty"`
	Opponent string `json:"opponent,omitempty"`
	DateFrom string `json:"date_from,omitempty"`
	DateTo   string `json:"date_to,omitempty"`
	NumGames int    `json:"num_games,omitempty"`
	Locale   string `json:"locale,omitempty"`
}

// TimeAt asks what time it is at an offset from UTC: "+03:00".
type TimeAt struct {
	UTCOffset string `json:"utc_offset"`
}

// Empty says whether there is nothing to do in c: no command, or only
// queries for nothing. The tool's description tells the model to call it
// with an empty query when it did not mean to call it.
func (c SearchCommands) Empty() bool {
	queries := slices.ContainsFunc(slices.Concat(c.SearchQuery, c.ImageQuery), func(q SearchQuery) bool { return q.Q != "" })
	return !queries && len(c.Open)+len(c.Click)+len(c.Find)+len(c.Screenshot)+
		len(c.Finance)+len(c.Weather)+len(c.Sports)+len(c.Time) == 0
}

// SearchSettings are how the server is to search, whatever the commands
// say: WebSearch's for this address, two of them written another way.
// Codex's SearchSettings, without its image_settings.
type SearchSettings struct {
	UserLocation      *UserLocation     `json:"user_location,omitempty"`
	SearchContextSize string            `json:"search_context_size,omitempty"`
	Filters           *WebSearchFilters `json:"filters,omitempty"`
	// AllowedCallers is who may use what is found: "direct", the model
	// itself. Codex always sends just that.
	AllowedCallers []string `json:"allowed_callers,omitempty"`
	// ExternalWebAccess: false, only what the server has of the pages;
	// "indexed", pages as they are now, if they are in its index; true,
	// any page.
	ExternalWebAccess any `json:"external_web_access,omitempty"`
}

// SearchReply is what the server sends back.
type SearchReply struct {
	// Output is what was found, text for the model to read. A command the
	// server could not do is there too, in words, with a 200 OK: an ID
	// that has no such reference, say.
	Output string `json:"output"`
	// EncryptedOutput is the same for the server alone to read. Codex puts
	// it nowhere since it took to Output (PR 26719), nor does kcodex.
	EncryptedOutput string `json:"encrypted_output"`
	// Results are what was found as data, for a program to show: raw, as
	// Codex keeps it. The API was seen to send null.
	Results json.RawMessage `json:"results"`
}

// Search asks the server to search: POST the base URL's /alpha/search,
// with the token, the headers and the query as for a request for the
// model, the 401 tried again with a new token, no redirect followed. So
// the token goes where the user has it go already, and nowhere else: not
// to a page that was found. A status other than 200 OK comes back as an
// *APIError. Codex's SearchClient (codex-api/src/endpoint/search.rs).
func (c *Client) Search(ctx context.Context, req SearchRequest) (*SearchReply, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out := outgoing{model: req.Model, path: "/alpha/search", body: body, header: req.Header}
	if c.Trace != nil {
		c.trace(out.line(), body)
	}
	resp, err := c.post(ctx, out)
	if err != nil {
		return nil, err
	}
	received := time.Now()
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	c.trace("← "+resp.Status, data)
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp, data, received)
	}
	var reply SearchReply
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, fmt.Errorf("the search reply is not what was expected (%s): %w", firstBytes(data), err)
	}
	return &reply, nil
}

// firstBytes is how data begins, to tell a page from a reply.
func firstBytes(data []byte) string {
	const most = 60
	data = bytes.TrimSpace(data)
	if len(data) > most {
		return fmt.Sprintf("%q…", data[:most])
	}
	return fmt.Sprintf("%q", data)
}
