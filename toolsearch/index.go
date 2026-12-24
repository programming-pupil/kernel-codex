// Package toolsearch finds tools by what they are for: the program's side
// of tool_search (codexapi.ToolSearch). A model that is not shown every
// tool says what it needs, in a few words; the tools whose names and
// descriptions have those words are what it is given. Lesson 65.
//
// No model is asked and nothing goes over the network: it is the search of
// words that search engines began with, BM25, over a hundred descriptions
// or a thousand. Codex's does the same with a library
// (core/src/tools/handlers/tool_search.rs); here it is a page of Go.
package toolsearch

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Index is what a search looks in: the words of each tool. It is built
// once from the tools and never changes; searches may run at once.
type Index struct {
	docs []doc
	in   map[string]int // how many of the tools have a word
	mean float64        // words in a tool, on average
}

// doc is one tool: a function, and the namespace it is in, if it is.
type doc struct {
	ns     codexapi.Tool // its Tools are not used; the zero Tool: none
	fn     codexapi.Tool
	times  map[string]float64 // how often it has each word
	length float64            // how many words it has
}

// New makes the index of tools: functions, and those in namespaces, in
// the order the requests would have them.
func New(tools []codexapi.Tool) *Index {
	x := &Index{in: map[string]int{}}
	for _, t := range tools {
		if t.Type != "namespace" {
			x.add(codexapi.Tool{}, t)
			continue
		}
		for _, fn := range t.Tools {
			x.add(t, fn)
		}
	}
	for _, d := range x.docs {
		x.mean += d.length / float64(len(x.docs))
	}
	return x
}

// add puts in the tool fn, of the namespace ns. What is searched is all
// the model would read of it, and the namespace's name and description:
// "billing" is a word people use for what is in it. The words of the name
// count no more than the others: counting them twice, three times, five
// times was tried on testdata/queries.txt, and moved one answer in forty.
func (x *Index) add(ns, fn codexapi.Tool) {
	text := []string{ns.Name, ns.Description, fn.Name, fn.Description}
	schema := fn.Parameters
	if len(fn.FullParameters) > 0 {
		schema = fn.FullParameters // also what was cut from the one sent (Lesson 48)
	}
	var s struct {
		Properties map[string]struct{ Description string }
	}
	if json.Unmarshal(schema, &s) == nil { // a custom tool has none
		for name, p := range s.Properties {
			text = append(text, name, p.Description)
		}
	}
	d := doc{ns: ns, fn: fn, times: map[string]float64{}}
	for _, t := range text {
		for _, w := range Words(t) {
			d.times[w]++
			d.length++
		}
	}
	for w := range d.times {
		x.in[w]++
	}
	x.docs = append(x.docs, d)
}

// Len is how many tools there are to find.
func (x *Index) Len() int { return len(x.docs) }

// Hit is a tool found.
type Hit struct {
	Name  string  // as Item.QualifiedName writes it: billing.create_refund
	Score float64 // more is better; only good to compare within one search
	Named bool    // the query has the tool's name

	doc *doc
}

// Search returns the tools that fit query, at most limit of them, the best
// first. First those the query names (named); then by score. A tool with
// none of the query's words is never found, so there may be fewer than
// limit, or none. Of tools as good as each other the one registered first
// comes first: the same query finds the same, in the same order.
func (x *Index) Search(query string, limit int) []Hit {
	ws := Words(query)
	slices.Sort(ws)
	ws = slices.Compact(ws) // a word said twice asks for no more
	spoken := mentions(query)
	var hits []Hit
	for i := range x.docs {
		d := &x.docs[i]
		h := Hit{Name: codexapi.QualifiedName(d.ns.Name, d.fn.Name), Named: d.named(query, spoken), doc: d}
		for _, w := range ws {
			h.Score += x.score(d, w)
		}
		if h.Score > 0 || h.Named {
			hits = append(hits, h)
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int {
		if a.Named != b.Named {
			if a.Named {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.Score, a.Score)
	})
	return hits[:min(len(hits), max(limit, 0))]
}

// How BM25 weighs a word, with the numbers most use, Codex's library too.
const (
	k1 = 1.2  // how soon more of the same word stops counting
	b  = 0.75 // how much of a long description's advantage is taken back
)

// score is what word w adds to d's score, 0 if d does not have it:
//
//	           N - n + 0.5             f × (k1 + 1)
//	ln( 1 + ————————————— ) × ————————————————————————————
//	              n + 0.5       f + k1 × (1 - b + b × L/mean)
//
// N tools, n of them with the word, f times in this one, which has L
// words. The first half is how rare the word is: of the 120 tools of
// examples/shop "order" is in 28, and says less than "refund", which is in
// 11. The second is how much of it the tool has: twice is better than
// once, ten times hardly better than five, and in a long text a word comes
// up more easily, so it counts less.
func (x *Index) score(d *doc, w string) float64 {
	f := d.times[w]
	if f == 0 {
		return 0
	}
	n := float64(x.in[w])
	rare := math.Log(1 + (float64(len(x.docs))-n+0.5)/(n+0.5))
	return rare * f * (k1 + 1) / (f + k1*(1-b+b*d.length/x.mean))
}

// mentions are the names in query: what is written as one word in it, with
// dots and dashes, "orders.get_order" or "mcp__orders__get_order".
func mentions(query string) []string {
	return strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != '.'
	})
}

// named says whether the query has the tool's name, for the model may know
// it from the user or from a file: then it is that tool that is wanted,
// however common the words in the name. A name of one word, "search", is
// no name in a longer query: it is what to do. Codex goes by the words
// alone; a tool asked for by name among others can be left out (issue
// 21503), and one of an MCP server asked for by its full name is not found
// at all (issue 56973).
func (d *doc) named(query string, spoken []string) bool {
	if strings.TrimSpace(query) == d.fn.Name {
		return true
	}
	for _, s := range spoken {
		s = strings.Trim(s, ".-")
		if s == d.fn.Name {
			if strings.ContainsAny(s, "_-") || strings.ToLower(s) != s {
				return true
			}
			continue
		}
		rest, ok := strings.CutSuffix(s, d.fn.Name)
		if !ok || d.ns.Name == "" {
			continue
		}
		for _, sep := range []string{".", "__"} {
			if of, ok := strings.CutSuffix(rest, sep); ok && (of == d.ns.Name || strings.HasSuffix(of, "__"+d.ns.Name)) {
				return true
			}
		}
	}
	return false
}

// Tools are the descriptions of hits, as a request has them: those of one
// namespace in one, where the first of them was. Codex merges them the
// same way (coalesce_loadable_tool_specs, tools/src/responses_api.rs).
func Tools(hits []Hit) []codexapi.Tool {
	var out []codexapi.Tool
	at := map[string]int{} // a namespace's place in out
	for _, h := range hits {
		if h.doc.ns.Name == "" {
			out = append(out, h.doc.fn)
			continue
		}
		i, ok := at[h.doc.ns.Name]
		if !ok {
			i = len(out)
			at[h.doc.ns.Name] = i
			out = append(out, codexapi.NamespaceTool(h.doc.ns.Name, h.doc.ns.Description))
		}
		out[i].Tools = append(out[i].Tools, h.doc.fn)
	}
	return out
}
