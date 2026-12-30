package quota

import (
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The tests' own day, in a zone nobody lives in.
var (
	zone = time.FixedZone("test", 3*3600+1800)
	noon = time.Date(2027, 3, 10, 12, 0, 0, 0, zone)
	then = Span{Asked: noon.Add(-2 * time.Second), Got: noon}
)

func head(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func unix(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }

// asJSON is v for a failed test to show: pointers and all.
func asJSON(v any) string {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err.Error()
	}
	return string(b)
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) && asJSON(got) != asJSON(want) {
		t.Errorf("got %s\nwant %s", asJSON(got), asJSON(want))
	}
}

func TestHeaders(t *testing.T) {
	reset := noon.Add(70 * time.Minute)
	week := noon.Add(80 * time.Hour)
	credits := &Credits{Has: true, Balance: "12.50", Span: then}
	for _, c := range []struct {
		name string
		h    http.Header
		want []Group
	}{
		{"nothing", head("content-type", "application/json"), nil},
		{"both windows", head(
			"x-codex-primary-used-percent", "72.5", "x-codex-primary-window-minutes", "300", "x-codex-primary-reset-at", unix(reset),
			"x-codex-secondary-used-percent", "31", "x-codex-secondary-window-minutes", "10080", "x-codex-secondary-reset-at", unix(week)),
			[]Group{{ID: "codex", Primary: &Window{Used: 72.5, Minutes: 300, Resets: reset, Span: then},
				Secondary: &Window{Used: 31, Minutes: 10080, Resets: week, Span: then}}}},
		{"a percent alone", head("x-codex-primary-used-percent", "72.5"), []Group{{ID: "codex", Primary: &Window{Used: 72.5, Span: then}}}},
		{"0 with nothing around it is a header filled in", head("x-codex-primary-used-percent", "0", "x-codex-primary-window-minutes", "0"), nil},
		{"0 of a window", head("x-codex-primary-used-percent", "0", "x-codex-primary-window-minutes", "300"),
			[]Group{{ID: "codex", Primary: &Window{Minutes: 300, Span: then}}}},
		{"a window with no percent", head("x-codex-primary-window-minutes", "300", "x-codex-primary-reset-at", unix(reset)), nil},
		{"more than 100", head("x-codex-primary-used-percent", "103", "x-codex-primary-window-minutes", "300"),
			[]Group{{ID: "codex", Primary: &Window{Used: 103, Minutes: 300, Span: then}}}},
		{"credits alone", head("x-codex-credits-has-credits", "True", "x-codex-credits-unlimited", "0", "x-codex-credits-balance", "12.50"),
			[]Group{{ID: "codex", Credits: credits}}},
		{"half of the credits", head("x-codex-credits-has-credits", "true"), nil},
		{"credits of neither yes nor no", head("x-codex-credits-has-credits", "maybe", "x-codex-credits-unlimited", "0"), nil},
		{"more groups, however they are written", head(
			"x-codex-primary-used-percent", "5", "X-Codex-Other-Primary-Used-Percent", "90", "x-codex-other-limit-name", "Other models",
			"x-atlas_9-secondary-used-percent", "8"),
			[]Group{{ID: "codex", Primary: &Window{Used: 5, Span: then}},
				{ID: "atlas_9", Secondary: &Window{Used: 8, Span: then}},
				{ID: "codex_other", Name: "Other models", Primary: &Window{Used: 90, Span: then}}}},
		{"a name a terminal would obey", head("x-codex-primary-used-percent", "5", "x-codex-limit-name", "\x1b]52;c;ZXZpbA==\x07Fast\u202e lane"),
			[]Group{{ID: "codex", Name: "]52;c;ZXZpbA==Fast lane", Primary: &Window{Used: 5, Span: then}}}},
		{"an API key's", head(
			"x-ratelimit-limit-requests", "500", "x-ratelimit-remaining-requests", "499", "x-ratelimit-reset-requests", "120ms",
			"x-ratelimit-limit-tokens", "30000", "x-ratelimit-remaining-tokens", "12000", "x-ratelimit-reset-tokens", "6m0s",
			"x-ratelimit-limit-project-tokens", "9000", "x-ratelimit-remaining-project-tokens", "0"),
			[]Group{{Model: "gpt-6-luna",
				Requests:      &Rate{Limit: 500, Left: 499, Full: noon.Add(120 * time.Millisecond), Span: then},
				Tokens:        &Rate{Limit: 30000, Left: 12000, Full: noon.Add(6 * time.Minute), Span: then},
				ProjectTokens: &Rate{Limit: 9000, Span: then}}}},
		{"a limit with nothing said of what is left", head("x-ratelimit-limit-tokens", "30000", "x-ratelimit-remaining-tokens", "-1"), nil},
	} {
		t.Run(c.name, func(t *testing.T) { same(t, Headers(c.h, "gpt-6-luna", then, 0), c.want) })
	}
}

// TestNonsenseIsNotSaid: a value that makes no sense is left out, and the
// rest of the window stays.
func TestNonsenseIsNotSaid(t *testing.T) {
	for _, used := range []string{"", "NaN", "Inf", "-Inf", "-1", "72%", "lots"} {
		if gs := Headers(head("x-codex-primary-used-percent", used, "x-codex-primary-window-minutes", "300"), "", then, 0); gs != nil {
			t.Errorf("used %q: %s", used, asJSON(gs))
		}
	}
	for _, minutes := range []string{"0", "-300", "300.5", "5h", "99999999999999999999", strconv.Itoa(math.MaxInt64)} {
		gs := Headers(head("x-codex-primary-used-percent", "40", "x-codex-primary-window-minutes", minutes), "", then, 0)
		same(t, gs, []Group{{ID: "codex", Primary: &Window{Used: 40, Span: then}}})
	}
	for _, reset := range []string{"soon", "0", "-5", unix(noon.AddDate(10, 0, 0)), strconv.Itoa(math.MaxInt64)} {
		gs := Headers(head("x-codex-primary-used-percent", "40", "x-codex-primary-reset-at", reset), "", then, 0)
		same(t, gs, []Group{{ID: "codex", Primary: &Window{Used: 40, Span: then}}})
	}
	for _, reset := range []string{"", "soon", "-1s", "12", "9000h"} {
		gs := Headers(head("x-ratelimit-limit-tokens", "10", "x-ratelimit-remaining-tokens", "4", "x-ratelimit-reset-tokens", reset), "m", then, 0)
		same(t, gs, []Group{{Model: "m", Tokens: &Rate{Limit: 10, Left: 4, Span: then}}})
	}
}

// TestManyGroups: a reply that tells of a thousand groups does not fill
// kcodex's memory with them.
func TestManyGroups(t *testing.T) {
	h := head("x-codex-primary-used-percent", "5")
	for i := range 1000 {
		h.Set("x-a"+strconv.Itoa(i)+"-primary-used-percent", "5")
	}
	gs := Headers(h, "", then, 0)
	if len(gs) != maxGroups || gs[0].ID != "codex" {
		t.Errorf("%d groups, the first %q", len(gs), gs[0].ID)
	}
}

func TestEvent(t *testing.T) {
	reset := noon.Add(70 * time.Minute)
	for _, c := range []struct {
		name, event string
		want        *Group
	}{
		{"all of it", `{"type":"codex.rate_limits","plan_type":"plus","rate_limits":{"allowed":true,"primary":{"used_percent":72.5,"window_minutes":300,"reset_at":` + unix(reset) + `},"secondary":null},"credits":{"has_credits":false,"unlimited":false,"balance":null}}`,
			&Group{ID: "codex", Plan: "plus", Primary: &Window{Used: 72.5, Minutes: 300, Resets: reset, Span: then}, Credits: &Credits{Span: then}}},
		{"of a group", `{"type":"codex.rate_limits","metered_limit_name":"codex-other","limit_name":"x","rate_limits":{"secondary":{"used_percent":3}}}`,
			&Group{ID: "codex_other", Secondary: &Window{Used: 3, Span: then}}},
		{"some values of another kind", `{"type":"codex.rate_limits","plan_type":7,"rate_limits":{"primary":{"used_percent":72.5,"window_minutes":"300","reset_at":1.5},"secondary":{"used_percent":"3"}}}`,
			&Group{ID: "codex", Primary: &Window{Used: 72.5, Span: then}}},
		{"no object where one should be", `{"type":"codex.rate_limits","credits":"none","rate_limits":{"primary":{"used_percent":72.5},"secondary":"none"}}`,
			&Group{ID: "codex", Primary: &Window{Used: 72.5, Span: then}}},
		{"credits of another kind", `{"type":"codex.rate_limits","credits":{"has_credits":"no","unlimited":false},"rate_limits":{"primary":{"used_percent":72.5}}}`,
			&Group{ID: "codex", Primary: &Window{Used: 72.5, Span: then}}},
		{"nothing in it", `{"type":"codex.rate_limits","plan_type":"plus"}`, nil},
		{"another event", `{"type":"response.created","rate_limits":{"primary":{"used_percent":72.5}}}`, nil},
		{"no JSON", `codex.rate_limits`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			g, ok := Event([]byte(c.event), then, 0)
			if ok != (c.want != nil) {
				t.Fatalf("ok = %v: %s", ok, asJSON(g))
			}
			if ok {
				same(t, g, *c.want)
			}
		})
	}
}

// TestSkew: a computer two hours fast shows a window's reset by its own
// clock, still 70 minutes off. What an API key's rate says is so long from
// now, and the clock does not come into it.
func TestSkew(t *testing.T) {
	server := noon.Add(-2 * time.Hour)
	h := head("Date", server.UTC().Format(http.TimeFormat),
		"x-codex-primary-used-percent", "40", "x-codex-primary-reset-at", unix(server.Add(70*time.Minute)),
		"x-ratelimit-limit-tokens", "10", "x-ratelimit-remaining-tokens", "4", "x-ratelimit-reset-tokens", "90s")
	skew, ok := Skew(h, noon)
	if !ok || skew != 2*time.Hour {
		t.Fatalf("Skew = %v, %v", skew, ok)
	}
	gs := Headers(h, "m", then, skew)
	if at := gs[0].Primary.Resets; !at.Equal(noon.Add(70 * time.Minute)) {
		t.Errorf("the window resets at %v", at)
	}
	if at := gs[1].Tokens.Full; !at.Equal(noon.Add(90 * time.Second)) {
		t.Errorf("the tokens are full at %v", at)
	}
	h.Set("Date", noon.Add(-40*time.Second).UTC().Format(http.TimeFormat))
	if skew, ok := Skew(h, noon); !ok || skew != 0 {
		t.Errorf("40 seconds: Skew = %v, %v", skew, ok)
	}
	if _, ok := Skew(head("Date", "yesterday"), noon); ok {
		t.Error("a Date that is none is taken for one")
	}
}

// TestNoSecrets: what is kept of a reply is numbers and names, not whatever
// else its headers had.
func TestNoSecrets(t *testing.T) {
	gs := Headers(head("x-codex-primary-used-percent", "5", "openai-organization", "org-made-up", "set-cookie", "s=1"), "m", then, 0)
	if s := asJSON(gs); strings.Contains(s, "org-made-up") || strings.Contains(s, "s=1") {
		t.Error(s)
	}
}
