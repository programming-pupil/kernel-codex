package apitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// SearchReply is one answer to a POST of a search (Lesson 64): Output, the
// text; or Body, sent as it is with a 200 OK, for a reply that is not the
// API's; or Err, the API's error, with its status.
type SearchReply struct {
	Output string
	Body   []byte
	Err    *codexapi.APIError
	// HangUp drops the connection instead of a reply.
	HangUp bool
	// Hold, if not nil, keeps the reply back until it is closed, or the
	// request ends: a test sees what happens while a search is under way.
	Hold chan struct{}
}

// ServeSearch makes the server search: POST /alpha/search next to the API
// (/v1/alpha/search, or where At says). reply says how to answer the nth
// request, from 1; a Web's Reply finds pages. The token is checked as for
// a request for the model (Accept). A request without an id or a model
// gets a 400, whatever reply says: the words are this server's own, not
// the API's. Without ServeSearch, /alpha/search is a 404, as at a server
// that has none.
func (s *Server) ServeSearch(reply func(n int, req codexapi.SearchRequest) SearchReply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.search = reply
}

// Searches returns every search asked for so far, oldest first, each with
// the headers it came with.
func (s *Server) Searches() []codexapi.SearchRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.searches)
}

func (s *Server) serveSearch(w http.ResponseWriter, r *http.Request, reply func(int, codexapi.SearchRequest) SearchReply, valid func(string) bool) {
	var req codexapi.SearchRequest
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error", Message: "apitest: " + err.Error()})
		return
	}
	req.Header = r.Header.Clone()
	s.mu.Lock()
	s.searches = append(s.searches, req)
	n := len(s.searches)
	s.mu.Unlock()
	if token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); valid != nil && !valid(token) {
		writeError(w, &codexapi.APIError{StatusCode: http.StatusUnauthorized, Type: "invalid_request_error",
			Code: "invalid_api_key", Message: "Incorrect API key provided: " + token + "."})
		return
	}
	for name, v := range map[string]string{"id": req.ID, "model": req.Model} {
		if v == "" {
			writeError(w, &codexapi.APIError{StatusCode: http.StatusBadRequest, Type: "invalid_request_error",
				Message: "apitest: a search without its " + name, Param: name})
			return
		}
	}
	got := reply(n, req)
	if got.Hold != nil {
		select {
		case <-got.Hold:
		case <-r.Context().Done():
			return
		}
	}
	switch {
	case got.HangUp:
		hangUp()
	case got.Err != nil:
		writeError(w, got.Err)
	case got.Body != nil:
		_, _ = w.Write(got.Body)
	default:
		w.Header().Set("Content-Type", "application/json")
		// The text comes twice, once for the server alone to read.
		_ = json.NewEncoder(w).Encode(map[string]any{"encrypted_output": "gAAAA…", "output": got.Output, "results": nil})
	}
}

// Page is a page of a Web.
type Page struct {
	URL, Title string
	Text       string // its lines
}

// Web is a small web for a server to search (Lesson 64): Reply goes to
// ServeSearch. It does search_query, open and find, and writes what it
// found the way the API was seen to: each result is named turn0search0,
// turn0search1…, a page opened turn1view0, the first number the requests
// so far with the same id. The names are kept by that id: under another
// one, the API was seen to answer 200 OK all the same, with
// invalidRef for a text, and so does this.
type Web struct {
	Pages []Page

	mu    sync.Mutex
	turns map[string]int            // requests so far, by id
	refs  map[string]map[string]int // the page each name is, by id
}

const (
	citation   = "\ue200cite\ue202%s\ue201"
	invalidRef = "Internal Error ()\n" + citation + " [wordlim: 200] Unable to resolve %s call due to invalid ref_id argument\n" +
		"L0: Unable to resolve %[2]s call due to invalid ref_id argument\n"
)

// Reply answers req with what is in w.Pages: the pages that have one of
// a query's words, in w's order.
func (w *Web) Reply(_ int, req codexapi.SearchRequest) SearchReply {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.turns == nil {
		w.turns, w.refs = map[string]int{}, map[string]map[string]int{}
	}
	if w.refs[req.ID] == nil {
		w.refs[req.ID] = map[string]int{}
	}
	turn := w.turns[req.ID]
	w.turns[req.ID]++
	found, views := 0, 0
	name := func(kind string, n *int, page int) string {
		ref := fmt.Sprintf("turn%d%s%d", turn, kind, *n)
		*n++
		if page >= 0 {
			w.refs[req.ID][ref] = page
		}
		return fmt.Sprintf(citation, ref)
	}
	var out []string
	for _, q := range req.Commands.SearchQuery {
		for i, p := range w.Pages {
			if p.has(q.Q) {
				out = append(out, fmt.Sprintf("%s (%s)\n%s [wordlim: 200] Crawled: today; %s\n", p.Title, p.URL, name("search", &found, i), p.Text))
			}
		}
	}
	open := func(what, refID, from string, first func(line string) bool) {
		i := w.page(req.ID, refID)
		if i < 0 {
			ref := fmt.Sprintf("turn%dview%d", turn, views)
			views++
			out = append(out, fmt.Sprintf(invalidRef, ref, what))
			return
		}
		p := w.Pages[i]
		lines := strings.Split(strings.TrimSuffix(p.Text, "\n"), "\n")
		var b strings.Builder
		fmt.Fprintf(&b, "%s (%s)\n%s [wordlim: 200] Crawled: today; Content type: text/html; Source: %s(%s); Total lines: %d\n",
			p.Title, p.URL, name("view", &views, i), what, from, len(lines))
		at := max(slices.IndexFunc(lines, first), 0)
		for n, l := range lines[at:] {
			fmt.Fprintf(&b, "L%d: %s\n", at+n, l)
		}
		out = append(out, b.String())
	}
	for _, o := range req.Commands.Open {
		open("open", o.RefID, compact(o), func(string) bool { return true })
	}
	for _, f := range req.Commands.Find {
		open("find", f.RefID, compact(f), func(l string) bool { return strings.Contains(l, f.Pattern) })
	}
	return SearchReply{Output: cut(strings.Join(out, strings.Repeat("-", 80)+"\n"), int(req.MaxOutputTokens))}
}

// page is the page refID names: a page's address, or a name given under
// this id; -1 if none.
func (w *Web) page(id, refID string) int {
	if i, ok := w.refs[id][refID]; ok {
		return i
	}
	return slices.IndexFunc(w.Pages, func(p Page) bool { return p.URL == refID })
}

func (p Page) has(query string) bool {
	text := strings.ToLower(p.Title + "\n" + p.Text)
	return slices.ContainsFunc(strings.Fields(strings.ToLower(query)), func(word string) bool { return strings.Contains(text, word) })
}

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// cut keeps s to tokens, four characters to each, as the API was seen to
// count, and ends what it cut with "...". 0: all of it.
func cut(s string, tokens int) string {
	if tokens == 0 || utf8.RuneCountInString(s) <= 4*tokens {
		return s
	}
	return string([]rune(s)[:4*tokens]) + "..."
}
