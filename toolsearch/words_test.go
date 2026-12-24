package toolsearch

import (
	"slices"
	"testing"
)

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		"get_order":                   {"get", "order"},
		"getOrder HTTPServer v2":      {"get", "order", "http", "server", "v2"},
		"What's the ETA, by day?":     {"s", "eta", "day"},
		"退款单":                         {"退款", "款单"},
		"查order的状态":                   {"查", "order", "的状", "状态"},
		"日历":                          {"日历"},
		"サーバー":                        {"サー", "ーバ", "バー"},
		"Straße café":                 {"straße", "café"},
		"":                            nil,
		"-- _ ..":                     nil,
		"YYYY-MM-DD":                  {"yyyi", "mm", "dd"},
		"give a customer their money": {"giv", "customer", "monei"},
	} {
		if got := Words(in); !slices.Equal(got, want) {
			t.Errorf("Words(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestStem: the forms of a word become one, and words that are not the same
// stay apart.
func TestStem(t *testing.T) {
	for _, forms := range [][]string{
		{"refund", "refunds", "refunded", "refunding"},
		{"invoice", "invoices", "invoiced", "invoicing"},
		{"cancel", "cancels", "cancelled", "canceled", "cancelling"},
		{"ship", "ships", "shipped", "shipping"},
		{"delivery", "deliveries"},
		{"address", "addresses", "addressed"},
		{"box", "boxes"},
		{"bill", "bills", "billed", "billing"},
		{"create", "creates", "created", "creating"},
		{"search", "searches", "searching"},
	} {
		for _, f := range forms[1:] {
			if stem(f) != stem(forms[0]) {
				t.Errorf("stem(%q) = %q, stem(%q) = %q", f, stem(f), forms[0], stem(forms[0]))
			}
		}
	}
	apart := []string{"order", "order_", "bill", "status", "stats", "address", "add", "price", "print", "read", "red", "need", "bring", "string", "ring", "bed", "class", "this", "gas", "yes"}
	seen := map[string]string{}
	for _, w := range apart {
		if was, ok := seen[stem(w)]; ok {
			t.Errorf("%q and %q are both %q", was, w, stem(w))
		}
		seen[stem(w)] = w
	}
}
