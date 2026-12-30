package spend

import (
	"cmp"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Money is an amount in dollars, counted in millionths of a millionth: a
// price of a dollar for a million tokens is 1,000,000 of them for one. All
// prices are whole numbers then, and so is every sum: nothing is lost or
// made up on the way, in whatever order the requests are added. It takes 9
// million dollars to run over.
type Money int64

// Dollar is one.
const Dollar Money = 1_000_000_000_000

// ParseMoney reads an amount in dollars, "0.0625", as it is written: a
// float64 has no 0.1.
func ParseMoney(s string) (Money, error) {
	whole, part, _ := strings.Cut(s, ".")
	if whole+part == "" || len(part) > 12 || strings.ContainsAny(s, "+-") {
		return 0, fmt.Errorf("%q is not an amount in dollars", s)
	}
	n, err := strconv.ParseInt(whole+part+strings.Repeat("0", 12-len(part)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not an amount in dollars", s)
	}
	return Money(n), nil
}

// String is m to the cent, or, of less than a dollar, to a hundredth of a
// cent; of less than a cent, its first two digits, for there most requests
// are: "$12.35", "$0.0463", "$0.000053".
func (m Money) String() string {
	if m < 0 {
		return "-" + (-m).String()
	}
	digits := 2
	switch {
	case m == 0:
		return "$0"
	case m < Dollar/100:
		for f := Dollar / 10; m < f; f /= 10 {
			digits++
		}
	case m < Dollar:
		digits = 4
	}
	digits = min(digits, 12)
	unit := Dollar
	for range digits {
		unit /= 10
	}
	n := (m + unit/2) / unit // to the nearest
	return "$" + fmt.Sprintf("%d.%0*d", n/(Dollar/unit), digits, n%(Dollar/unit))
}

// Rates are what one token costs.
type Rates struct {
	Input, Output Money
	// Cached is input read from the cache; Written, input kept there,
	// Written12 for twelve hours. Pictures is input that is pictures.
	Cached, Written, Written12, Pictures Money
	// Search is what one web search the server runs costs.
	Search Money
}

// Rate is the price of one token at d dollars for a million.
func Rate(d Money) Money { return d / 1_000_000 }

// searchPrice is what OpenAI takes for a web search its server runs: $10 for a
// thousand. What it finds is input, and in the counts already.
const searchPrice = Dollar / 100

// Of is what c costs at these rates.
//
// Input has all of it in: what was read from the cache and what was kept
// there, each at its own price and not at the plain one as well. Output has
// the reasoning in.
func (r Rates) Of(c Counts) Money {
	plain := max(c.Input-c.Cached-c.Written-c.Pictures, 0)
	return Money(plain)*r.Input + Money(c.Cached)*r.Cached + Money(c.Pictures)*r.Pictures +
		Money(c.Written-c.Written12)*r.Written + Money(c.Written12)*r.Written12 +
		Money(c.Output)*r.Output + Money(c.Searches)*r.Search
}

// PricesRead is the day the prices of OpenAI's in this package were read. A
// session of another day may have had others.
const PricesRead = "2026-12-30"

// page is the price list, as the page has it.
//
//go:embed prices.md
var page string

// openAI is what each Kind costs there.
var openAI = must(parsePage(page))

func must(m map[Kind]Rates, err error) map[Kind]Rates {
	if err != nil {
		panic("spend: prices.md: " + err.Error())
	}
	return m
}

// parsePage reads a price list: a part for each service tier, a row for each
// model.
func parsePage(page string) (map[Kind]Rates, error) {
	all := map[Kind]Rates{}
	tier := ""
	for line := range strings.Lines(page) {
		line = strings.TrimSpace(line)
		if t, ok := strings.CutPrefix(line, "## "); ok {
			tier = t
			continue
		}
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "| "), "|")
		model, cells := strings.TrimSpace(cells[0]), cells[1:]
		if tier == "pictures" {
			if err := pictureRow(all, model, cells); err != nil {
				return nil, fmt.Errorf("%s: %w", model, err)
			}
			continue
		}
		if len(cells) != 3 && len(cells) != 10 {
			return nil, fmt.Errorf("%s: %d prices", model, len(cells))
		}
		prices := [10]Money{-1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
		for i, c := range cells {
			var err error
			if prices[i], err = cell(c); err != nil {
				return nil, fmt.Errorf("%s: %w", model, err)
			}
		}
		if len(cells) == 3 { // one price, however long the request is
			copy(prices[5:], prices[:3])
		}
		for i, long := range []bool{false, true} {
			if r, ok := rates([5]Money(prices[i*5:])); ok {
				all[Kind{Model: model, Tier: tier, Long: long}] = r
			}
		}
	}
	return all, nil
}

// cell is the price in a cell for one token; -1 if there is none.
func cell(s string) (Money, error) {
	s = strings.TrimSpace(s)
	if s == "-" {
		return -1, nil
	}
	d, err := ParseMoney(strings.TrimPrefix(s, "$"))
	return Rate(d), err
}

// rates are five cells of a row: input, output, cached, kept for half an hour
// and for twelve. False if there is no price at all. Input with no price of
// its own for the cache costs what other input does: the models before
// GPT-5.6 do not count what they keep, and some never read it back cheaper.
func rates(p [5]Money) (Rates, bool) {
	if p[0] < 0 || p[1] < 0 {
		return Rates{}, false
	}
	or := func(m Money) Money {
		if m < 0 {
			return p[0]
		}
		return m
	}
	return Rates{Input: p[0], Output: p[1], Cached: or(p[2]), Written: or(p[3]), Written12: or(p[4]), Pictures: p[0], Search: searchPrice}, true
}

// pictureRow takes a row of the Images API's: what is read has two prices,
// one for words and one for pictures. What comes out is pictures.
func pictureRow(all map[Kind]Rates, model string, cells []string) error {
	in, err := cell(cells[1])
	if err != nil {
		return err
	}
	out, err := cell(cells[2])
	if err != nil {
		return err
	}
	k := Kind{Model: model, Tier: "default"}
	r := all[k]
	if strings.TrimSpace(cells[0]) == "Image" {
		r.Pictures, r.Output = in, out
	} else {
		r.Input, r.Cached, r.Written, r.Written12 = in, in, in, in
	}
	all[k] = r
	return nil
}

// Prices are what the config says that requests cost at the providers that
// are not OpenAI, by provider and model; OpenAI's own list is always there. A
// price is the provider's: the same model costs something else elsewhere, and
// there OpenAI's list says nothing.
type Prices map[string]map[string]Rates

// PerMillion are the rates of a model that costs so many dollars for a
// million tokens. What is nil costs what other input does.
func PerMillion(input, output float64, cached, written *float64) (Rates, error) {
	p := [5]Money{0, 0, -1, -1, -1}
	for i, d := range []*float64{&input, &output, cached, written, written} {
		if d == nil {
			continue
		}
		m, err := ParseMoney(strconv.FormatFloat(*d, 'f', -1, 64))
		if err != nil {
			return Rates{}, err
		}
		p[i] = Rate(m)
	}
	r, _ := rates(p)
	r.Search = 0 // nobody has said
	return r, nil
}

// OpenAI is the provider the list in this package is for.
const OpenAI = "openai"

// snapshot is what the name of a model of one day ends with.
var snapshot = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)

// Rates are what a token costs in a request of k. The error says what there
// is no price for: that is no reason to say it cost nothing.
func (p Prices) Rates(k Kind) (Rates, error) {
	from := cmp.Or(k.Provider, OpenAI)
	if from != OpenAI {
		if r, ok := p[from][k.Model]; ok {
			return r, nil
		}
		return Rates{}, fmt.Errorf("no price for %s at %s", cmp.Or(k.Model, "a model not named"), from)
	}
	if k.Model == "" {
		return Rates{}, errors.New("no price for a model not named")
	}
	at := Kind{Tier: k.Tier, Long: k.Long}
	switch k.Tier {
	case "", "auto", "standard":
		at.Tier = "default"
	case "priority": // what fast was called until 2026-07-30
		at.Tier = "fast"
	}
	for _, model := range []string{k.Model, snapshot.ReplaceAllString(k.Model, "")} {
		at.Model = model
		if r, ok := openAI[at]; ok {
			return r, nil
		}
	}
	what := k.Model
	if at.Tier != "default" {
		what += " in the tier " + k.Tier
	}
	if k.Long {
		what += " with over 272,000 tokens of input"
	}
	return Rates{}, fmt.Errorf("no price for %s", what)
}

// Bill is what an account comes to.
type Bill struct {
	Money    Money
	Requests int // how many that is for
	// Unpriced is what else there is, by why it has no price: how many
	// requests.
	Unpriced map[string]int
}

// Bill is what a comes to at these prices. What the server gave no counts of
// is not in it: Account.Unsaid says how many those are.
func (p Prices) Bill(a Account) Bill {
	var b Bill
	for _, k := range a.Models() {
		t := a.Kinds[k]
		r, err := p.Rates(k)
		if err != nil {
			if b.Unpriced == nil {
				b.Unpriced = map[string]int{}
			}
			b.Unpriced[err.Error()] += t.Requests
			continue
		}
		b.Money += r.Of(t.Counts)
		b.Requests += t.Requests
	}
	return b
}
