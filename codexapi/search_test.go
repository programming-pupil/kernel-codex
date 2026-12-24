package codexapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// searchServer answers in memory, without a port, and keeps what it got.
type searchServer struct {
	status []int    // for each request; 200 after the last
	header []string // a Location for each request, "" for none
	reply  string
	got    []*http.Request
	bodies []string
}

func (s *searchServer) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	n := len(s.got)
	s.got, s.bodies = append(s.got, r), append(s.bodies, string(body))
	resp := &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(s.reply)), Request: r}
	if n < len(s.status) {
		resp.StatusCode, resp.Status = s.status[n], http.StatusText(s.status[n])
	}
	if n < len(s.header) && s.header[n] != "" {
		resp.Header.Set("Location", s.header[n])
	}
	return resp, nil
}

// TestSearch: what a search sends, and where: next to /responses, with
// the token, the provider's headers and query, and this request's own
// header; what the model wrote, and nothing it did not. The reply's text
// comes back, and what is meant for the server alone, apart.
func TestSearch(t *testing.T) {
	s := &searchServer{reply: `{"encrypted_output":"gAAA","output":"found","results":[{"type":"text_result"}]}`}
	c := &Client{BaseURL: "https://gw.test/openai/v1", APIKey: "test-key", HTTP: &http.Client{Transport: s},
		Header: http.Header{"X-Org": {"lab"}}, Query: url.Values{"api-version": {"2026-01-01"}}}
	var cmds SearchCommands
	args := `{"search_query":[{"q":"wal","recency":7,"domains":["sqlite.org"]}],"open":[{"ref_id":"turn0search0","lineno":0}],` +
		`"finance":[{"ticker":"BTC","type":"crypto","market":""}],"sports":[{"fn":"schedule","league":"nba"}],"made_up":1}`
	if err := json.Unmarshal([]byte(args), &cmds); err != nil {
		t.Fatal(err)
	}
	reply, err := c.Search(context.Background(), SearchRequest{ID: "s-1", Model: "m", Input: []Item{UserMessage("hi")}, Commands: cmds,
		Settings:        SearchSettings{AllowedCallers: []string{"direct"}, ExternalWebAccess: false, Filters: &WebSearchFilters{AllowedDomains: []string{"sqlite.org"}}},
		MaxOutputTokens: 10_000, Header: http.Header{"X-Turn": {"t-1"}}})
	if err != nil || reply.Output != "found" || reply.EncryptedOutput != "gAAA" || string(reply.Results) != `[{"type":"text_result"}]` {
		t.Fatalf("reply %+v, %v", reply, err)
	}
	r := s.got[0]
	if r.Method != http.MethodPost || r.URL.String() != "https://gw.test/openai/v1/alpha/search?api-version=2026-01-01" {
		t.Errorf("%s %s", r.Method, r.URL)
	}
	for h, want := range map[string]string{"Authorization": "Bearer test-key", "X-Org": "lab", "X-Turn": "t-1", "Content-Type": "application/json", "Accept": ""} {
		if got := r.Header.Get(h); got != want {
			t.Errorf("%s: %q, want %q", h, got, want)
		}
	}
	want := `{"id":"s-1","model":"m","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"commands":` +
		strings.TrimSuffix(args, `,"made_up":1}`) + `},"settings":{"filters":{"allowed_domains":["sqlite.org"]},"allowed_callers":["direct"],"external_web_access":false},"max_output_tokens":10000}`
	if s.bodies[0] != want {
		t.Errorf("body\n%s\nwant\n%s", s.bodies[0], want)
	}
}

// TestSearchErrors: a status other than 200 is an *APIError, a page in
// place of a reply says how it begins, a redirect is not followed, and a
// token that ran out is changed once.
func TestSearchErrors(t *testing.T) {
	search := func(s *searchServer, auth Credentials) error {
		c := &Client{BaseURL: "https://gw.test/v1", APIKey: "test-key", Auth: auth, HTTP: &http.Client{Transport: s}}
		_, err := c.Search(context.Background(), SearchRequest{ID: "s-1", Model: "m"})
		return err
	}
	page := "<!DOCTYPE html><html><head><title>Just a moment...</title></head><body>" + strings.Repeat("x", 5000)
	var ae *APIError
	if err := search(&searchServer{status: []int{403}, reply: page}, nil); !errors.As(err, &ae) || ae.StatusCode != 403 || !strings.Contains(ae.Message, "Just a moment") {
		t.Errorf("403 with a page: %v", err)
	}
	if err := search(&searchServer{reply: page}, nil); err == nil || len(err.Error()) > 300 || !strings.Contains(err.Error(), `not what was expected ("<!DOCTYPE html>`) {
		t.Errorf("200 with a page: %v", err)
	}
	s := &searchServer{status: []int{307}, header: []string{"https://elsewhere.test/"}}
	if err := search(s, nil); err == nil || len(s.got) != 1 || !strings.Contains(err.Error(), "redirected to https://elsewhere.test/, not followed") {
		t.Errorf("redirect: %v, %d requests", err, len(s.got))
	}
	s = &searchServer{status: []int{401}, reply: `{"output":"found"}`}
	auth := &rotating{}
	if err := search(s, auth); err != nil || len(s.got) != 2 || s.got[1].Header.Get("Authorization") != "Bearer test-token-2" {
		t.Errorf("401: %v, %d requests", err, len(s.got))
	}
}

// TestSearchCommandsEmpty: what the tool's description tells the model to
// send when it did not mean to call is nothing to do.
func TestSearchCommandsEmpty(t *testing.T) {
	for args, empty := range map[string]bool{
		`{}`: true, `{"search_query":[{"q":""}]}`: true, `{"response_length":"short"}`: true, `{"search_query":[]}`: true,
		`{"search_query":[{"q":""},{"q":"wal"}]}`: false, `{"image_query":[{"q":"wal"}]}`: false, `{"open":[{"ref_id":"turn0search0"}]}`: false,
		`{"time":[{"utc_offset":"+08:00"}]}`: false,
	} {
		var c SearchCommands
		if err := json.Unmarshal([]byte(args), &c); err != nil || c.Empty() != empty {
			t.Errorf("%s: empty %v, %v; want %v", args, c.Empty(), err, empty)
		}
	}
}
