package websearch

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Lesson 64: the same settings, for a search kcodex asks for itself with
// a call of web.run.

// Settings are c as a search request has it: what Tool says, in the words
// of that address. Codex's search_settings (ext/web-search/src/extension.rs).
func (c Config) Settings() codexapi.SearchSettings {
	s := codexapi.SearchSettings{SearchContextSize: c.ContextSize, AllowedCallers: []string{"direct"}, ExternalWebAccess: false}
	switch c.Mode {
	case Indexed:
		s.ExternalWebAccess = "indexed"
	case Live:
		s.ExternalWebAccess = true
	}
	if t, ok := c.Tool(); ok {
		s.Filters, s.UserLocation = t.WebSearch.Filters, t.WebSearch.UserLocation
	}
	return s
}

// Allows says why the user's AllowedDomains do not let a call do what it
// asks for; nil if they do.
//
// The server keeps the searches to them (Settings' filters), and nothing
// else: with sqlite.org alone allowed, it was seen to open a page of
// go.dev. Codex leaves it at that ("Native filters only the query",
// core/src/model_search.rs). Here the call goes nowhere: an address must
// be on an allowed site; so must the sites a query names. A reference
// (turn0search0) is to something found before, on an allowed site. Where
// a link of a page goes only the server knows, so none is followed: the
// model is told to open its address.
//
// What it cannot hold is an allowed page that sends the server on to
// another site.
func (c Config) Allows(cmds codexapi.SearchCommands) error {
	if len(c.AllowedDomains) == 0 {
		return nil
	}
	only := "the user allows only these sites: " + strings.Join(c.AllowedDomains, ", ")
	if len(cmds.Click) > 0 {
		return errors.New("a link cannot be followed with click, for where it goes is not known here; open its address instead; " + only)
	}
	for _, a := range Addresses(cmds) {
		if !c.allowsSite(Site(a)) {
			return fmt.Errorf("%s may not be opened: %s", a, only)
		}
	}
	for _, q := range slices.Concat(cmds.SearchQuery, cmds.ImageQuery) {
		for _, d := range q.Domains {
			if !c.allowsSite(Site(d)) {
				return fmt.Errorf("%s may not be searched: %s", d, only)
			}
		}
	}
	return nil
}

// Addresses are the pages a call wants to read that it names by their address, and not as
// something the server found before (turn0search0).
func Addresses(cmds codexapi.SearchCommands) (as []string) {
	for _, o := range cmds.Open {
		as = append(as, o.RefID)
	}
	for _, o := range cmds.Find {
		as = append(as, o.RefID)
	}
	for _, o := range cmds.Screenshot {
		as = append(as, o.RefID)
	}
	return slices.DeleteFunc(as, reference.MatchString)
}

// reference is a name the server gave to something it found.
var reference = regexp.MustCompile(`^turn[0-9]+[a-z]+[0-9]+$`)

// Site is the site of an address, "" if it has none kcodex can tell: that
// one no list allows. The model may leave out the scheme.
func Site(address string) string {
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func (c Config) allowsSite(site string) bool {
	return site != "" && slices.ContainsFunc(c.AllowedDomains, func(d string) bool {
		d = strings.ToLower(d)
		return site == d || strings.HasSuffix(site, "."+d)
	})
}

// DescribeCommands says for a person what a call of web.run asks for: the
// first thing it does, and how many more there are. "" if nothing. A page
// asked for by its reference is just that: where it is, the server knows.
// Codex says the first, too (command_action in ext/web-search/src/tool.rs),
// and of a reference, or of the weather, nothing.
func DescribeCommands(c codexapi.SearchCommands) string {
	var all []string
	for _, q := range slices.Concat(c.SearchQuery, c.ImageQuery) {
		if q.Q != "" {
			all = append(all, q.Q)
		}
	}
	for _, o := range c.Open {
		all = append(all, o.RefID)
	}
	for _, o := range c.Click {
		all = append(all, fmt.Sprintf("link %d in %s", o.ID, o.RefID))
	}
	for _, o := range c.Find {
		all = append(all, fmt.Sprintf("'%s' in %s", o.Pattern, o.RefID))
	}
	for _, o := range c.Screenshot {
		all = append(all, fmt.Sprintf("page %d of %s", o.PageNo+1, o.RefID))
	}
	for _, o := range c.Finance {
		all = append(all, "price of "+o.Ticker)
	}
	for _, o := range c.Weather {
		all = append(all, "weather in "+o.Location)
	}
	for _, o := range c.Sports {
		all = append(all, o.League+" "+o.Fn)
	}
	for _, o := range c.Time {
		all = append(all, "time at UTC"+o.UTCOffset)
	}
	switch len(all) {
	case 0:
		return ""
	case 1:
		return all[0]
	}
	return fmt.Sprintf("%s (+%d more)", all[0], len(all)-1)
}
