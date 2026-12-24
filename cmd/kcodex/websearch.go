package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/provider"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 63: web_search and [tools.web_search], for kcodex exec.

// webSearch is how the model may search: as cfg has it, as far as provider
// id goes, within what an admin allows. The string, if not "", is for the
// user: the provider cannot do what web_search asks for, and what is done
// instead. Codex goes as far as the provider does too, and says nothing.
func webSearch(cfg config.Values, rules config.Rules, id string, prov provider.Info) (kc.WebSearch, string) {
	allowed := rules.AllowedWebSearchModes
	if allowed == nil {
		allowed = websearch.Modes
	}
	s := cfg.Search()
	was := s.Mode
	s.Mode = was.Within(prov.SearchModes(allowed))
	switch {
	case s.Mode == was:
		return s, ""
	case s.On():
		return s, fmt.Sprintf("web_search = %q: provider %s fetches no pages for it: using %q", was, id, s.Mode)
	}
	return s, fmt.Sprintf("web_search = %q is ignored: provider %s has no web search that may be used", was, id)
}

// searcher is who searches for web.run (Lesson 64): the client m sends its
// requests with, if its provider has the service; its key, its headers,
// its proxy are the same. nil: nobody, and web_search it is.
func searcher(m model.Model, prov provider.Info) kc.Searcher {
	if c := clientOf(m); c != nil && prov.SupportsStandaloneWebSearch {
		return c
	}
	return nil
}

// clientOf is the client m sends its requests with; nil if m does not
// speak the Responses API.
func clientOf(m model.Model) *codexapi.Client {
	switch m := m.(type) {
	case *model.WebSocket:
		return m.Client
	case model.Streaming:
		return m.Client
	}
	return nil
}

// searchLine says for the header how the model may search: the user pays
// for each search.
func searchLine(ts []codexapi.Tool) string {
	for _, t := range ts {
		ws := t.WebSearch
		if ws == nil {
			continue
		}
		mode := websearch.Live
		switch {
		case ws.ExternalWebAccess != nil && !*ws.ExternalWebAccess:
			mode = websearch.Cached
		case ws.IndexedWebAccess != nil && *ws.IndexedWebAccess:
			mode = websearch.Indexed
		}
		line := string(mode)
		if f := ws.Filters; f != nil {
			line += ", only " + strings.Join(f.AllowedDomains, ", ")
		}
		return line
	}
	return ""
}

// searchHeader is searchLine for a session whose model may have web.run
// (Lesson 64): how it searches is not in the tool, but in how the session
// is set.
func searchHeader(ts []codexapi.Tool, how kc.WebSearch) string {
	for _, t := range ts {
		if t.Type == "namespace" && slices.ContainsFunc(t.Tools, func(fn codexapi.Tool) bool { return tools.IsWebRun(t.Name, fn.Name) }) {
			if hosted, ok := how.Tool(); ok {
				return searchLine([]codexapi.Tool{hosted})
			}
		}
	}
	return searchLine(ts)
}

// webRun says in a few words what a call of web.run asks for; false for a
// call of another tool, or one that asks for nothing. Lesson 64.
func webRun(c codexapi.Item) (string, bool) {
	if !tools.IsWebRun(c.Namespace, c.Name) {
		return "", false
	}
	var cmds codexapi.SearchCommands
	if json.Unmarshal([]byte(c.Arguments), &cmds) != nil {
		return "", false
	}
	what := strings.Join(strings.Fields(harmless(websearch.DescribeCommands(cmds))), " ")
	return what, what != ""
}

// foundPages is what a call of web.run found, for the user: the title and
// the address of each page, not the pages. The model's text has them on
// the line before the page's reference, which is written between two
// characters no terminal shows. If none is where it is expected, all of
// the text.
func foundPages(output string) string {
	lines := strings.Split(output, "\n")
	var pages []string
	for i, l := range lines {
		if i > 0 && strings.HasPrefix(l, "\ue200cite") && !slices.Contains(pages, lines[i-1]) { // two queries may find the same
			pages = append(pages, lines[i-1])
		}
	}
	if pages == nil {
		pages = lines
	}
	return harmless(strings.Join(pages, "\n"))
}

// harmless is s without what a terminal would obey rather than show: the
// words are a stranger's, or the model's, who has read a stranger's.
func harmless(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Co, r) {
			return -1
		}
		return r
	}, s)
}
