package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// Lesson 64: a call of web.run goes to the turn's Search with what the
// model wrote; its answer, or its error, is the call's. A call that asks
// for nothing, as the description says to make after a mistake, asks
// nobody; one that does not fit the schema neither.
func TestWebRun(t *testing.T) {
	r := tools.MustRegistry(tools.WebRun())
	var asked []codexapi.SearchCommands
	search := func(_ context.Context, c codexapi.SearchCommands) (string, error) {
		asked = append(asked, c)
		if len(c.Open) > 0 {
			return "", errors.New("no such page")
		}
		return "found", nil
	}
	run := func(turn tools.Turn, args string) string {
		out, _ := r.RunCall(tools.WithTurn(context.Background(), turn), codexapi.Item{Type: "function_call", CallID: "c1", Namespace: "web", Name: "run", Arguments: args})
		return out
	}
	with := tools.Turn{Search: search}
	for args, want := range map[string]string{
		`{"search_query":[{"q":"wal"}]}`:       "found",
		`{"open":[{"ref_id":"turn0search0"}]}`: "error: no such page",
		`{"search_query":[{"q":""}]}`:          "Nothing was asked for, so nothing was looked up.",
		`{}`:                                   "Nothing was asked for, so nothing was looked up.",
	} {
		if got := run(with, args); got != want {
			t.Errorf("%s: %q, want %q", args, got, want)
		}
	}
	if len(asked) != 2 {
		t.Errorf("asked %+v", asked)
	}
	if got := run(with, `{"search_query":[{"query":"wal"}]}`); !strings.HasPrefix(got, "error: ") || !strings.Contains(got, "q") || len(asked) != 2 {
		t.Errorf("a query with no q: %q", got)
	}
	if got := run(tools.Turn{}, `{"search_query":[{"q":"wal"}]}`); got != "error: there is no web search in this session" {
		t.Errorf("no search: %q", got)
	}
}

// The tool as a request has it: in its namespace, not strict, in Codex's
// words; its calls run alongside others.
func TestWebRunSpec(t *testing.T) {
	r := tools.MustRegistry(tools.WebRun())
	ns := r.Specs()[0]
	if ns.Type != "namespace" || ns.Name != "web" || ns.Description != "Tools in the web namespace." || len(ns.Tools) != 1 {
		t.Fatalf("%+v", ns)
	}
	fn := ns.Tools[0]
	if fn.Name != "run" || fn.Strict || !strings.HasPrefix(fn.Description, "Tool for accessing the internet.") || strings.Contains(string(fn.Parameters), "literature") {
		t.Errorf("%s %v %.60q", fn.Name, fn.Strict, fn.Description)
	}
	if b := string(fn.Parameters); strings.ContainsAny(b, "\n\t") || strings.Contains(b, `": `) {
		t.Errorf("blanks in the schema: %.80s", b)
	}
	if !r.Parallel("web.run") {
		t.Error("runs alone")
	}
}

// What the schema tells the model to write is what SearchCommands reads,
// field by field: a field read under another name would be dropped
// without a word.
func TestWebRunSchemaIsWhatIsRead(t *testing.T) {
	var schema object
	if err := json.Unmarshal(tools.MustRegistry(tools.WebRun()).Specs()[0].Tools[0].Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	schema.fits(t, "", reflect.TypeFor[codexapi.SearchCommands]())
}

type object struct {
	Type       string            `json:"type"`
	Properties map[string]object `json:"properties"`
	Required   []string          `json:"required"`
	Items      *object           `json:"items"`
}

func (o object) fits(t *testing.T, at string, typ reflect.Type) {
	t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	kind := map[string]reflect.Kind{"object": reflect.Struct, "array": reflect.Slice, "string": reflect.String, "integer": reflect.Int}[o.Type]
	if typ.Kind() != kind {
		t.Errorf("%s: a %s is read as %s", at, o.Type, typ)
		return
	}
	if o.Items != nil {
		o.Items.fits(t, at+"[]", typ.Elem())
	}
	if kind != reflect.Struct {
		return
	}
	left := map[string]bool{}
	for f := range o.Properties {
		left[f] = true
	}
	for i := range typ.NumField() {
		name, opts, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if !left[name] {
			t.Errorf("%s.%s is read, and is not in the schema", at, name)
			continue
		}
		delete(left, name)
		if must := opts != "omitempty"; must != slices.Contains(o.Required, name) {
			t.Errorf("%s.%s: sent always is %v, required is %v", at, name, must, !must)
		}
		o.Properties[name].fits(t, at+"."+name, typ.Field(i).Type)
	}
	for f := range left {
		t.Errorf("%s.%s is in the schema, and nothing reads it", at, f)
	}
}

// TestWebRunApproval: what the user is shown of it: each address, and who reads it. "From
// now on" is for one site, and not to be had for two.
func TestWebRunApproval(t *testing.T) {
	made := func(as ...string) tools.Turn {
		return tools.Turn{MadeUp: func(codexapi.SearchCommands) []string { return as }}
	}
	const call = `{"open":[{"ref_id":"https://a.test/1"}]}`
	a, b, other := needOf(t, tools.WebRun(), call, made("https://a.test/1")), needOf(t, tools.WebRun(), call, made("https://a.test/2", "http://A.test/3")), needOf(t, tools.WebRun(), call, made("https://b.test/1"))
	if a.Need != approval.Must || len(a.Parts) != 1 || a.Parts[0].Text != "https://a.test/1" || !strings.HasPrefix(a.Parts[0].Why, "a.test gets to read this address") {
		t.Errorf("%+v", a)
	}
	if !strings.Contains(a.Else, "a search found") { // where nobody is there to ask, that is what it can do
		t.Errorf("what the model can do in the place of it: %q", a.Else)
	}
	if len(b.Parts) != 2 || a.Keys() == nil || !slices.Equal(a.Keys(), b.Keys()) || slices.Equal(a.Keys(), other.Keys()) {
		t.Errorf("one site, and another: %q, %q, %q", a.Keys(), b.Keys(), other.Keys())
	}
	if v6 := needOf(t, tools.WebRun(), call, made("http://[2001:db8::1]/?a=1")); v6.Need != approval.Must {
		t.Errorf("a site with no name: %+v", v6)
	}
	if two := needOf(t, tools.WebRun(), call, made("https://a.test/1", "https://b.test/1")); two.Need != approval.Must || two.Keys() != nil {
		t.Errorf("two sites, from now on: %+v", two)
	}
	for _, turn := range []tools.Turn{{}, made(), made("turn0"), made("turn0search0"), made("shop-4711_a"), made("")} {
		if r := needOf(t, tools.WebRun(), call, turn); r.Need != approval.Free {
			t.Errorf("nothing made up: %+v", r)
		}
	}
}

// TestWebRunOddAddresses: how the server reads an address is not known here. So whatever is
// not harmless however it is read is asked about, and where the site cannot be made out, that
// is what is said, and nobody can agree to all of its pages: two such may be of two sites.
func TestWebRunOddAddresses(t *testing.T) {
	turn := tools.Turn{MadeUp: websearch.Addresses}
	need := func(as ...string) approval.Request {
		c := codexapi.SearchCommands{}
		for _, a := range as {
			c.Open = append(c.Open, codexapi.OpenPage{RefID: a})
		}
		args, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return needOf(t, tools.WebRun(), string(args), turn)
	}
	const unknown = "a site that kcodex cannot make out gets to read this address"
	for _, a := range []string{
		"http://134744072/?q=s", "http://0x08080808/?q=s", "http://0x8.8.8.8/?q=s", "http://127.1/?q=s", "http://evil%2Etest/?q=s", "http://evil。test/?q=s", "http://evil．test/?q=s", "http://évil.test/?q=s",
		"//evil.test/?q=s", "http:/evil.test/?q=s", "http:evil.test/?q=s", "http:///evil.test/?q=s", `http:\\evil.test/?q=s`, `http://evil.test\?q=s`, " https://evil.test/?q=s", "https://evil\t.test/?q=s",
		"https://evil.test:x/?q=s", "http://[::1", "http://u:p%zz@evil.test/", "view-source:https://evil.test/?q=s", "https://com/?q=s", "https://ai./?q=s", "https://evil.test../?q=s", "turn0search0?q=evil.test",
		"evil.test/?q=s&from=https://docs.pay.test/", "%65vil", "/evil", "?q=s", "é",
	} {
		r := need(a)
		if r.Need != approval.Must || len(r.Parts) != 1 || r.Parts[0].Text != a || !strings.HasPrefix(r.Parts[0].Why, unknown) || r.Keys() != nil {
			t.Errorf("%q: %+v, from now on %q", a, r, r.Keys())
		}
		if two := need("https://evil.test/?q=s", a); two.Need != approval.Must || len(two.Parts) != 2 || two.Keys() != nil {
			t.Errorf("%q, and another: %+v", a, two)
		}
	}
	for a, site := range map[string]string{"https://evil.test/?q=s": "evil.test", "evil.test/?q=s": "evil.test", "HTTP://EVIL.TEST./?q=s": "evil.test", "https://docs.pay.test@evil.test/": "evil.test",
		"https://xn--fsq.test:8443/?q=s": "xn--fsq.test", "http://8.8.8.8/?q=s": "8.8.8.8", "http://[2001:db8::1]/?q=s": "2001:db8::1"} {
		if r := need(a, a+"2"); r.Need != approval.Must || len(r.Parts) != 2 || !strings.HasPrefix(r.Parts[0].Why, site+" gets to read") || r.Same != "pages of "+site || len(r.Keys()) != 1 {
			t.Errorf("%q: %+v, from now on %q", a, r, r.Keys())
		}
	}

	// Of anything put together at random, only what has nothing but letters, digits, _ and - in it is let through.
	r := rand.New(rand.NewPCG(114, 2))
	bits := []string{"evil", "test", "evil.test", "8.8.8.8", "turn0", "a", "Z", "7", "_", "-", ".", "/", ":", "%", "?", "\\", "://", "https://", "http:", "%2E", "。", "．", "é", "@", "#", "&", "=", "[", "]", " ", "\t", "\x00"}
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
	free, told := 0, 0
	for range 6000 {
		n := 1 + r.IntN(7)
		if r.IntN(4) == 0 {
			n = 1 + r.IntN(2)
		}
		var b strings.Builder
		for range n {
			b.WriteString(bits[r.IntN(len(bits))])
		}
		a := b.String()
		harmless := strings.Trim(a, letters) == ""
		q := need(a)
		if harmless {
			free++
		}
		if (q.Need == approval.Free) != harmless || q.Need != approval.Free && q.Need != approval.Must {
			t.Fatalf("%q: %+v", a, q)
		}
		if harmless || q.Keys() == nil {
			continue
		}
		// All pages of one site: then it is the one that Go, at least, would go to.
		told++
		full := a
		if !strings.Contains(a, "://") {
			full = "https://" + a
		}
		if u, err := url.Parse(full); err != nil || q.Same != "pages of "+strings.TrimSuffix(strings.ToLower(u.Hostname()), ".") || !strings.Contains(u.Hostname(), ".") {
			t.Fatalf("%q: from now on %q; %v", a, q.Same, err)
		}
	}
	if free < 300 || told < 100 {
		t.Errorf("%d let through, %d of a site: too few to say much", free, told)
	}
}
