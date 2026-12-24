package toolsearch

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// shop is the 120 tools of ../examples/shop.
func shop(t testing.TB) []codexapi.Tool {
	t.Helper()
	b, err := os.ReadFile("../examples/shop/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var ts []codexapi.Tool
	if err := json.Unmarshal(b, &ts); err != nil {
		t.Fatal(err)
	}
	return ts
}

// TestQueries: of testdata/queries.txt, how often the right tool comes
// first, in the first 3, in the first 8. The numbers are what the search
// did when it was written: a change that makes it worse fails here, and
// one that makes it better says by how much.
func TestQueries(t *testing.T) {
	b, err := os.ReadFile("testdata/queries.txt")
	if err != nil {
		t.Fatal(err)
	}
	x := New(shop(t))
	if x.Len() != 120 {
		t.Fatalf("%d tools, want 120", x.Len())
	}
	groups := [][]int{} // the places of the right tools, 0: not found
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			if strings.HasSuffix(line, ":") {
				groups = append(groups, nil)
			}
			continue
		}
		query, want, _ := strings.Cut(line, "|")
		place := 1 + slices.IndexFunc(x.Search(query, 120), func(h Hit) bool { return h.Name == want })
		groups[len(groups)-1] = append(groups[len(groups)-1], place)
		t.Logf("%3d  %-45.45s %s", place, query, want)
	}
	for i, want := range [][4]int{{40, 26, 35, 39}, {6, 5, 5, 6}} {
		got := [4]int{len(groups[i])}
		for _, p := range groups[i] {
			for j, within := range []int{1, 3, 8} {
				if 0 < p && p <= within {
					got[j+1]++
				}
			}
		}
		if got != want {
			t.Errorf("group %d: queries, first, in 3, in 8 = %v, want %v", i, got, want)
		}
	}
}

// found are the names of the tools a search in tools finds.
func found(tools []codexapi.Tool, query string, limit int) []string {
	var names []string
	for _, h := range New(tools).Search(query, limit) {
		names = append(names, h.Name)
	}
	return names
}

func fn(name, description string) codexapi.Tool {
	return codexapi.Tool{Type: "function", Name: name, Description: description, Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}
}

// TestSearchOrder: a rarer word counts more, more of a word counts more,
// and a word in a long description less than in a short one; none of the
// words is not found; the same good, the one registered first.
func TestSearchOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tools []codexapi.Tool
		query string
		want  []string
	}{
		{"rare", []codexapi.Tool{fn("a", "order box"), fn("b", "order bag"), fn("c", "parcel bag"), fn("d", "order cup")}, "order parcel", []string{"c", "a", "b", "d"}},
		{"more", []codexapi.Tool{fn("a", "refund box cup"), fn("b", "refund refund cup"), fn("c", "bag bag bag")}, "refund", []string{"b", "a"}},
		{"short", []codexapi.Tool{fn("a", "refund box cup bag pen ink"), fn("b", "refund"), fn("c", "pen")}, "refund", []string{"b", "a"}},
		{"none", []codexapi.Tool{fn("a", "box")}, "refund", nil},
		{"same", []codexapi.Tool{fn("a", "x1 box"), fn("b", "x2 box"), fn("c", "x3 box")}, "box", []string{"a", "b", "c"}},
		{"twice said", []codexapi.Tool{fn("a", "order"), fn("b", "parcel"), fn("c", "parcel")}, "parcel parcel parcel order", []string{"a", "b", "c"}},
		{"only stop words", []codexapi.Tool{fn("a", "what to do with it")}, "what is it", nil},
		{"nothing", []codexapi.Tool{fn("a", "box")}, "  ", nil},
	} {
		if got := found(tc.tools, tc.query, 8); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q finds %q, want %q", tc.name, tc.query, got, tc.want)
		}
	}
	many := New(shop(t))
	for limit, want := range map[int]int{3: 3, 0: 0, -1: 0} {
		if got := len(many.Search("order", limit)); got != want {
			t.Errorf("limit %d: %d tools, want %d", limit, got, want)
		}
	}
	if got := New(nil).Search("order", 8); len(got) != 0 {
		t.Errorf("no tools: found %v", got)
	}
}

// TestSearchAgain: the same search finds the same, in the same order, each
// time, though the words of a tool are kept in a map.
func TestSearchAgain(t *testing.T) {
	const query = "customer order number refund product"
	want := found(shop(t), query, 120)
	for range 50 {
		if got := found(shop(t), query, 120); !slices.Equal(got, want) {
			t.Fatalf("found\n%q\nthen\n%q", want, got)
		}
	}
}

// TestSearchOneThing: gpt-6-luna, asked to refund an order, looked for all
// of it at once: "look up order details and issue partial refund …". Two
// things compete for eight places, and one may lose; each by itself is
// among the first. The model is told so (parameters).
func TestSearchOneThing(t *testing.T) {
	x := New(shop(t))
	place := func(query, name string) int {
		return 1 + slices.IndexFunc(x.Search(query, 120), func(h Hit) bool { return h.Name == name })
	}
	const both = "Find order details and issue partial refund for damaged arrival; order lookup and refund tool"
	if n := place(both, "orders.get_order"); n <= DefaultLimit {
		t.Errorf("both at once: orders.get_order is number %d; the advice is not needed", n)
	}
	if n := place("look up order details", "orders.get_order"); n < 1 || n > 3 {
		t.Errorf("one thing: orders.get_order is number %d", n)
	}
	if n := place("issue partial refund", "billing.create_refund"); n < 1 || n > 3 {
		t.Errorf("the other: billing.create_refund is number %d", n)
	}
}

// TestSearchReads: what is searched: the namespace, the name and the
// description, the parameters, with those the model is not shown.
func TestSearchReads(t *testing.T) {
	tool := codexapi.Tool{Type: "function", Name: "run_it", Description: "Does things.",
		Parameters:     json.RawMessage(`{"type":"object","properties":{"depot":{"type":"string"}}}`),
		FullParameters: json.RawMessage(`{"type":"object","properties":{"depot":{"type":"string","description":"Which warehouse."}}}`)}
	tools := []codexapi.Tool{codexapi.NamespaceTool("logistics", "Lorries.", tool), codexapi.CustomTool("draw", "A sketch.", nil), fn("x", "y z")}
	for _, q := range []string{"logistics", "lorry", "run", "thing", "depot", "warehouse"} {
		if got := found(tools, q, 8); !slices.Equal(got, []string{"logistics.run_it"}) {
			t.Errorf("%q finds %q", q, got)
		}
	}
	if got := found(tools, "sketch", 8); !slices.Equal(got, []string{"draw"}) {
		t.Errorf("a custom tool: %q", got)
	}
}

// TestSearchByName: a tool named in the query comes first, however common
// its words, and whichever way the name is written; a word that is some
// tool's name too is only a word in a longer query.
func TestSearchByName(t *testing.T) {
	tools := []codexapi.Tool{
		codexapi.NamespaceTool("mail", "Mail.", fn("get_order_mail", "Get the order mail: get order, get order."), fn("search", "Look for mail.")),
		codexapi.NamespaceTool("orders", "Orders.", fn("get_order", "One of them.")),
		codexapi.NamespaceTool("web", "Pages.", fn("search", "Look for pages.")),
		fn("listAll", "Lists."), fn("search_mail", "Mail mail mail."),
	}
	for query, want := range map[string]string{
		"get_order":                          "orders.get_order",
		"orders.get_order":                   "orders.get_order",
		"orders__get_order":                  "orders.get_order",
		"mcp__orders__get_order":             "orders.get_order",
		"use orders.get_order. Then mail":    "orders.get_order",
		"mail mail (get_order) mail":         "orders.get_order",
		"listAll mail":                       "listAll",
		"web.search mail":                    "web.search",
		"search mail":                        "search_mail",
		"myorders.get_order_mail mail order": "mail.get_order_mail",
	} {
		got := found(tools, query, 8)
		if len(got) == 0 || got[0] != want {
			t.Errorf("%q finds %q, want %s first", query, got, want)
		}
	}
	if got := found(tools, "search", 8); len(got) < 2 || got[0] != "mail.search" || got[1] != "web.search" {
		t.Errorf("two tools of the name: %q", got)
	}
	for _, h := range New(tools).Search("myorders.get_order, theirs__get_order", 8) {
		if h.Named {
			t.Errorf("a tool of another service's name is taken for %s", h.Name)
		}
	}
}

// TestTools: tools found in one namespace come in one, in the order found;
// it is where the first of them was.
func TestTools(t *testing.T) {
	tools := []codexapi.Tool{
		codexapi.NamespaceTool("a", "About a.", fn("one", "red"), fn("two", "red red"), fn("three", "blue")),
		fn("plain", "red"),
	}
	got := Tools(New(tools).Search("red", 8))
	want := []codexapi.Tool{codexapi.NamespaceTool("a", "About a.", tools[0].Tools[1], tools[0].Tools[0]), tools[1]}
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Errorf("Tools =\n%s\nwant\n%s", gb, wb)
	}
}

// BenchmarkNew is what a search costs: the index is built for each.
func BenchmarkNew(b *testing.B) {
	tools := shop(b)
	for b.Loop() {
		New(tools).Search("refund an order", 8)
	}
}
