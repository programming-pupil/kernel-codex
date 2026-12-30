package spend

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/promptcache"
)

func TestMoney(t *testing.T) {
	for in, want := range map[string]string{
		"0": "$0", "12": "$12.00", "12.345": "$12.35", "1": "$1.00", "0.0625": "$0.0625", "0.99996": "$1.0000",
		"0.0123456": "$0.0123", "0.0053": "$0.0053", "0.00526": "$0.0053", "0.000053": "$0.000053", "0.0000000001": "$0.00000000010", "0.000000000001": "$0.000000000001",
		"9000000": "$9000000.00",
	} {
		m, err := ParseMoney(in)
		if err != nil || m.String() != want {
			t.Errorf("%s: %s, %v; want %s", in, m, err, want)
		}
	}
	if s := (-Dollar).String(); s != "-$1.00" {
		t.Error(s)
	}
	for _, in := range []string{"", ".", "-1", "+1", "1e3", "$1", "0.0000000000001", "99999999999"} {
		if m, err := ParseMoney(in); err == nil {
			t.Errorf("%q: %d, want an error", in, m)
		}
	}
}

// TestPage: rows of the list against what the page says in words: a longer
// request costs twice the input and half as much again of the output; and
// against Lesson 77's rates for the cache.
func TestPage(t *testing.T) {
	if n := len(openAI); n < 100 {
		t.Fatalf("%d prices read", n)
	}
	for k, r := range openAI {
		if r.Input <= 0 || r.Output <= 0 || r.Cached <= 0 || r.Written < r.Input || r.Written12 < r.Written || r.Cached > r.Input {
			t.Errorf("%+v: %+v", k, r)
		}
		if long, ok := openAI[Kind{Model: k.Model, Tier: k.Tier, Long: true}]; ok && !k.Long && long != r {
			if long.Input != 2*r.Input || long.Output*2 != 3*r.Output {
				t.Errorf("%+v: a longer request costs %+v", k, long)
			}
		}
	}
	for _, m := range []string{"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.2-sol", "gpt-6.1-sol", "gpt-6.1-terra", "gpt-6-luna", "gpt-6-sol", "gpt-6-astra", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna"} {
		r := openAI[Kind{Model: m, Tier: "default"}]
		for ttl, written := range map[string]Money{promptcache.TTL30m: r.Written, promptcache.TTL12h: r.Written12} {
			want := promptcache.RatesOf(m, ttl)
			if float64(r.Cached) != want.Read*float64(r.Input) || float64(written) != want.Write*float64(r.Input) {
				t.Errorf("%s, %s: %+v, Lesson 77 has %+v", m, ttl, r, want)
			}
		}
	}
}

// TestCatalogPriced: each model kcodex knows of has a price, but for those
// the page has none for.
func TestCatalogPriced(t *testing.T) {
	var none []string
	for _, m := range models.BundledCatalog().Models {
		if _, err := Prices(nil).Rates(Kind{Model: m.Slug}); err != nil {
			none = append(none, m.Slug)
		}
	}
	if want := []string{"codex-auto-review", "gpt-daybreak-blue-latest", "gpt-daybreak-red-latest"}; !slices.Equal(slices.Sorted(slices.Values(none)), want) {
		t.Errorf("no price for %q, want %q", none, want)
	}
}

func money(t *testing.T, s string) Money {
	t.Helper()
	m, err := ParseMoney(s)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestBill: requests worked out by hand from the page.
func TestBill(t *testing.T) {
	cached := 0.1
	own, err := PerMillion(1, 2.5, &cached, nil)
	if err != nil {
		t.Fatal(err)
	}
	prices := Prices{"mine": {"house": own}}
	const M = 1_000_000
	for _, tt := range []struct {
		name string
		e    Entry
		want string // the money, or what there is no price for
	}{
		{"plain", Entry{Model: "gpt-6-luna", Tier: "default", Counts: &Counts{Input: 100_000, Output: 10_000}}, "0.015"},
		{"each kind of input once", Entry{Model: "gpt-6-luna", Counts: &Counts{Input: 100_000, Cached: 50_000, Written: 40_000, Written12: 10_000, Output: 10_000, Reasoning: 9_000}},
			"0.01275"}, // 10,000 × 0.10 + 50,000 × 0.01 + 30,000 × 0.125 + 10,000 × 0.25 + 10,000 × 0.50, by the million
		{"fast", Entry{Model: "gpt-6-luna", Tier: "fast", Counts: &Counts{Input: 100_000, Output: 10_000}}, "0.03"},
		{"by its old name", Entry{Model: "gpt-6-luna", Tier: "priority", Counts: &Counts{Input: 100_000, Output: 10_000}}, "0.03"},
		{"flex", Entry{Model: "gpt-6-luna", Tier: "flex", Counts: &Counts{Input: 100_000, Output: 10_000}}, "0.0075"},
		{"at the edge", Entry{Model: "gpt-6-luna", Counts: &Counts{Input: 272_000}}, "0.0272"},
		{"one over it, all of it", Entry{Model: "gpt-6-luna", Counts: &Counts{Input: 272_001, Output: 100}}, "0.0544752"},
		{"over it, most of it read from the cache", Entry{Model: "gpt-6-luna", Counts: &Counts{Input: 300_000, Cached: 299_000}}, "0.00618"},
		{"one price however long", Entry{Model: "gpt-5.2", Counts: &Counts{Input: M}}, "1.75"},
		{"a model that does not count what it keeps", Entry{Model: "gpt-5.5", Counts: &Counts{Input: 100_000, Written: 50_000}}, "0.5"},
		{"a model of one day", Entry{Model: "gpt-6-luna-2026-11-02", Counts: &Counts{Input: M / 10}}, "0.01"},
		{"searches", Entry{Model: "gpt-6-luna", Counts: &Counts{Input: 10_000, Searches: 3}}, "0.031"},
		{"a picture from words and a picture", Entry{For: Image, Model: "gpt-image-2", Counts: &Counts{Input: 1_500, Pictures: 1_000, Output: 400}}, "0.0225"},
		{"a model nobody knows", Entry{Model: "gpt-7", Counts: &Counts{Input: 5}}, "no price for gpt-7"},
		{"a tier it has not", Entry{Model: "gpt-6.2-sol", Tier: "flex", Counts: &Counts{Input: 5}}, "no price for gpt-6.2-sol in the tier flex"},
		{"too long for its tier", Entry{Model: "gpt-5.5", Tier: "fast", Counts: &Counts{Input: 300_000}}, "no price for gpt-5.5 in the tier fast with over 272,000 tokens of input"},
		{"no name", Entry{Counts: &Counts{Input: 5}}, "no price for a model not named"},
		{"another provider's", Entry{Provider: "mine", Model: "house", Tier: "x", Counts: &Counts{Input: M, Cached: M / 2, Written: M / 4, Output: M, Searches: 9}}, "3.05"},
		{"OpenAI's model, at another", Entry{Provider: "mine", Model: "gpt-6-luna", Counts: &Counts{Input: 5}}, "no price for gpt-6-luna at mine"},
	} {
		var a Account
		a.Add(tt.e)
		b := prices.Bill(a)
		if strings.HasPrefix(tt.want, "no price") {
			if b.Money != 0 || b.Requests != 0 || len(b.Unpriced) != 1 || b.Unpriced[tt.want] != 1 {
				t.Errorf("%s: %+v, want %q", tt.name, b, tt.want)
			}
			continue
		}
		if want := money(t, tt.want); b.Money != want || b.Requests != 1 || b.Unpriced != nil {
			t.Errorf("%s: %d, %v; want %d", tt.name, b.Money, b.Unpriced, want)
		}
	}
}

// TestBillInAnyOrder: the requests of a session, a bill each, come to what
// the account of all comes to, to the last digit, in any order: they are
// whole numbers. (Of float64s, neither holds.)
func TestBillInAnyOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 9))
	names := []string{"gpt-6-luna", "gpt-6.2-sol", "gpt-5.5", "gpt-7"}
	var es []Entry
	for range 500 {
		in := r.Int64N(400_000)
		read := r.Int64N(in + 1)
		written := r.Int64N(in - read + 1)
		es = append(es, Entry{Model: names[r.IntN(len(names))], Tier: []string{"", "default", "fast"}[r.IntN(3)],
			Counts: &Counts{Input: in, Cached: read, Written: written, Written12: r.Int64N(written + 1), Output: r.Int64N(9_000), Searches: r.Int64N(3)}})
	}
	var one Money
	for _, e := range es {
		one += Prices(nil).Bill(Sum([]Entry{e})).Money
	}
	all := Prices(nil).Bill(Sum(es))
	slices.Reverse(es)
	again := Prices(nil).Bill(Sum(es))
	if all.Money != one || again.Money != one || all.Unpriced["no price for gpt-7"] == 0 || all.Requests >= len(es) {
		t.Errorf("one by one %d, at once %d, the other way round %d; unpriced %v", one, all.Money, again.Money, all.Unpriced)
	}
}
