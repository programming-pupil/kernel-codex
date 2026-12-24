package main

import (
	"fmt"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/provider"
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
	if !prov.SupportsStandaloneWebSearch {
		return nil
	}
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
