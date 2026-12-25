package threadstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 44: a search of what was said in the sessions, not of their
// titles alone (ListParams.Title): the words of the user and of the
// model, and nothing else of a session's file, its tool outputs, its
// settings, its JSON keys. Codex's thread/search, which its local store
// has: other stores may not (its search_threads is "Unsupported" unless
// a store has one). kcodex the same, the Go way: a Store that can search
// is a Searcher.

// SearchParams say what to search for, and how the sessions found are
// listed: as ListParams.
type SearchParams struct {
	// Term is what to look for: as it is said, in any case. "" is
	// refused.
	Term string
	// PageSize, Cursor, Sort, Archived: as a list's. The Cursor of a
	// search is the Next of the search before.
	PageSize int
	Cursor   string
	Sort     SortKey
	Archived bool
}

// SearchHit is a session found, and where: Snippet, the words around the
// first place it was said, in a line.
type SearchHit struct {
	ThreadInfo
	Snippet string
}

// SearchPage is a page of a search.
type SearchPage struct {
	Items []SearchHit
	// Next, if not "", is the cursor of the page after.
	Next string
}

// Searcher is a Store that searches what was said in its sessions.
type Searcher interface {
	Search(p SearchParams) (*SearchPage, error)
}

// errNoTerm: a search for nothing. Codex's words.
var errNoTerm = errors.New("thread/search requires search_term")

// ErrNoArchivedSearch: the store is no Searcher, and its archived
// sessions cannot be read back to be searched.
var ErrNoArchivedSearch = errors.New("threadstore: this store cannot search its archived sessions")

// Search searches s: by its own Search, if it is a Searcher; else each
// session listed is read back (Load) and searched in turn. Archived
// sessions cannot be read back: their search needs a Searcher.
func Search(s Store, p SearchParams) (*SearchPage, error) {
	if se, ok := s.(Searcher); ok {
		return se.Search(p)
	}
	m, err := newMatcher(p.Term)
	if err != nil {
		return nil, err
	}
	if p.Archived {
		return nil, ErrNoArchivedSearch
	}
	page := &SearchPage{}
	lp := ListParams{PageSize: MaxPageSize, Cursor: p.Cursor, Sort: p.Sort}
	for {
		list, err := s.List(lp)
		if err != nil {
			return nil, err
		}
		for _, i := range list.Items {
			saved, err := s.Load(i.ID)
			if errors.Is(err, ErrNotFound) {
				continue // gone since it was listed
			}
			if err != nil {
				return nil, err
			}
			if snip, ok := m.inLines(saved.Lines); ok {
				if done := page.add(SearchHit{i, snip}, p); done {
					return page, nil
				}
			}
		}
		if list.Next == "" {
			return page, nil
		}
		lp.Cursor = list.Next
	}
}

// add adds hit to the page; done once the page is full and there is one
// more: the page's last, Next after it.
func (page *SearchPage) add(hit SearchHit, p SearchParams) (done bool) {
	n := ListParams{PageSize: p.PageSize}.size()
	if len(page.Items) == n {
		last := page.Items[n-1]
		page.Next = cursorAfter(last.ThreadInfo, ListParams{Sort: p.Sort}.sort())
		return true
	}
	page.Items = append(page.Items, hit)
	return false
}

// searchSorted is a page of a search of sessions, sorted as listed: each
// is looked at by find, in order, until the page has one more than its
// size. Codex checks the files ripgrep found the same way, in the order
// of its list (finish_search).
func searchSorted(sessions []ThreadInfo, p SearchParams, find func(ThreadInfo) (string, bool, error)) (*SearchPage, error) {
	page := &SearchPage{}
	for _, i := range sessions {
		snip, ok, err := find(i)
		if err != nil {
			return nil, err
		}
		if ok && page.add(SearchHit{i, snip}, p) {
			break
		}
	}
	return page, nil
}

// matcher finds a term in a session's file: first in its lines as they
// are written, JSON-escaped (line), quickly, then in the words said, as
// they are (text). Codex's RolloutSnippetMatcher, with its two regexes.
type matcher struct {
	line func(b []byte) bool
	text *regexp.Regexp
}

func newMatcher(term string) (*matcher, error) {
	if term == "" {
		return nil, errNoTerm
	}
	asWritten, err := inJSON(term, false) // as rollout writes lines: < is <, not \u003c
	if err != nil {
		return nil, err
	}
	m := &matcher{line: foldContains(asWritten), text: regexp.MustCompile("(?i)" + regexp.QuoteMeta(term))}
	// Up to Lesson 76 what was said was written with \u003c, and those
	// files are there still.
	if old, err := inJSON(term, true); err == nil && old != asWritten {
		now, before := m.line, foldContains(old)
		m.line = func(b []byte) bool { return now(b) || before(b) }
	}
	return m, nil
}

// inJSON is s as it stands in a JSON string, without its quotes.
func inJSON(s string, escapeHTML bool) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(escapeHTML)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	quoted := strings.TrimSuffix(b.String(), "\n")
	return quoted[1 : len(quoted)-1], nil
}

// foldContains is a test of b: has it term, in any case? Go's regexp,
// (?i), looks for it at some 100 MB/s; a term with no letter that has a
// case (中文, 42) is looked for as it is, a term of ASCII in a copy of b
// with its ASCII letters made small, both at more than 1 GB/s. A term
// with other letters, the regexp. (In that copy, the two letters outside
// ASCII that fold to k and s, the Kelvin sign and the long s, are not
// made k and s: a term written with them is not found.)
func foldContains(term string) func(b []byte) bool {
	switch {
	case !hasCase(term):
		t := []byte(term)
		return func(b []byte) bool { return bytes.Contains(b, t) }
	case isASCII(term):
		t := lowerASCII([]byte(term))
		return func(b []byte) bool { return bytes.Contains(lowerASCII(b), t) }
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(term))
	return re.Match
}

// hasCase: s has a letter that has another case.
func hasCase(s string) bool {
	for _, r := range s {
		if unicode.SimpleFold(r) != r {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// lowerASCII is a copy of b, its letters A to Z made a to z: bytes of
// UTF-8 other than those stay as they are.
func lowerASCII(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		out[i] = c
	}
	return out
}

// inFile is the snippet of the first line of r in which the term was said:
// ok false if in none. A line is read only if it has the term as written
// in a file: most are passed by unread.
func (m *matcher) inFile(r io.Reader) (string, bool, error) {
	br := bufio.NewReader(r)
	for {
		b, err := br.ReadBytes('\n')
		if len(b) > 0 && m.line(b) {
			var l rollout.Line
			if json.Unmarshal(b, &l) == nil {
				if snip, ok := m.inLine(l); ok {
					return snip, true, nil
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
	}
}

// inLines is inFile, for lines read back.
func (m *matcher) inLines(lines []rollout.Line) (string, bool) {
	for _, l := range lines {
		if snip, ok := m.inLine(l); ok {
			return snip, true
		}
	}
	return "", false
}

// inLine is the snippet of the term in what line says, if it says it.
func (m *matcher) inLine(l rollout.Line) (string, bool) {
	said, ok := saidIn(l)
	if !ok {
		return "", false
	}
	return excerpt(said, m.text)
}

// saidIn is what was said in a line: the text of a message of the user,
// or of the model. Not a developer message, a tool's output, a call's
// arguments, a setting: none is said in the conversation; nor are the
// labels around a picture (Lesson 60). Codex's
// conversation_text_from_item.
func saidIn(l rollout.Line) (string, bool) {
	if l.Type != rollout.ResponseItemLine {
		return "", false
	}
	var item struct {
		Type    string                 `json:"type"`
		Role    string                 `json:"role"`
		Content []codexapi.ContentPart `json:"content"`
	}
	if json.Unmarshal(l.Payload, &item) != nil || item.Type != "message" || (item.Role != "user" && item.Role != "assistant") {
		return "", false
	}
	words, _ := userinput.Said(item.Content)
	text := strings.Join(words, " ")
	return text, strings.TrimSpace(text) != ""
}

// Around the term, a snippet has SnippetBefore characters before it,
// SnippetAfter after it: Codex's MATCH_CONTEXT_BEFORE_CHARS,
// MATCH_CONTEXT_AFTER_CHARS. (Codex counts one more before: its
// char_indices().rev().nth(48) is the 49th.)
const (
	SnippetBefore = 48
	SnippetAfter  = 96
)

// excerpt is the words of text around the first place re is, its spaces
// made one: "... " before it if it does not start text, " ..." after if
// it does not end it. Codex's excerpt_around_match.
func excerpt(text string, re *regexp.Regexp) (string, bool) {
	loc := re.FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	start := loc[0]
	for n := 0; n < SnippetBefore && start > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(text[:start])
		start -= size
	}
	end := loc[1]
	for n := 0; n < SnippetAfter && end < len(text); n++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	snip := strings.Join(strings.Fields(text[start:end]), " ")
	if snip == "" {
		return "", false
	}
	if start > 0 {
		snip = "... " + snip
	}
	if end < len(text) {
		snip += " ..."
	}
	return snip, true
}
