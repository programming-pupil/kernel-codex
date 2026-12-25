package codemode_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// Lesson 73: store and load.

// with runs src with what is in s.
func with(t *testing.T, s *codemode.Store, src string) codemode.Outcome {
	t.Helper()
	return codemode.Run(t.Context(), codemode.Script{Source: src, Store: s, Limits: codemode.Limits{Busy: time.Minute}}) // megabytes, under -race
}

// TestStoreForTheNext: what one script stores, the next one loads, as it
// was; and it is a copy each time.
func TestStoreForTheNext(t *testing.T) {
	s := new(codemode.Store)
	out := with(t, s, `
		const orders = [{id: "A-1", sum: 12.5, paid: null, "名字": "杯子", at: new Date(0)}];
		store("orders", orders);
		orders[0].sum = 0;               // what is stored is what it was then
		store("n", 1); store("n", 2);    // the last one counts
		store(7, "a number is a key too");
		store("bad", [new Error("no such order")]);
		store("gone", {a: undefined});
		store("__proto__", {__proto__: null, "constructor": 1});
		return load("orders")[0].sum`)
	if out.Err != nil || shown(out) != "12.5" {
		t.Fatalf("stored: %q, %v", shown(out), out.Err)
	}
	want := `["orders" (87 B) "n" (1 B) "7" (23 B) "bad" (24 B) "gone" (2 B) "__proto__" (17 B)]`
	if got := fmt.Sprint(out.Stored); got != want {
		t.Errorf("Stored is %s\nwant      %s", got, want)
	}
	for src, want := range map[string]string{
		`return load("orders")`:                                     `[{"id":"A-1","sum":12.5,"paid":null,"名字":"杯子","at":"1970-01-01T00:00:00.000Z"}]`,
		`return load("n") + 1`:                                      `3`,
		`return load("7") + load(7)`:                                `a number is a key tooa number is a key too`,
		`return load("bad")`:                                        `["Error: no such order"]`,
		`return load("gone")`:                                       `{}`,
		`return load("__proto__")`:                                  `{"constructor":1}`,
		`load("orders")[0].id = "B"; return load("orders")[0].id`:   `A-1`,
		`load("orders").push(1); return load("orders").length`:      `1`,
		`return [typeof load("nothing"), load("nothing") ?? "new"]`: `["undefined","new"]`,
	} {
		if out := with(t, s, src); out.Err != nil || shown(out) != want || out.Stored != nil {
			t.Errorf("%s gave %q, %v, stored %v; want %q", src, shown(out), out.Err, out.Stored, want)
		}
	}
	// A script without a store has one of its own.
	if out := with(t, nil, `store("a", 1); return load("a")`); out.Err != nil || shown(out) != "1" {
		t.Errorf("without a store: %q, %v", shown(out), out.Err)
	}
}

// TestStoreRefuses: what JSON would lose is an error that says what to do,
// and what was stored before is still there. So is what is too much.
func TestStoreRefuses(t *testing.T) {
	s := new(codemode.Store)
	if out := with(t, s, `store("k", "before"); for (let i = 0; i < 99; i++) store("n" + i, i)`); out.Err != nil {
		t.Fatal(out.Err)
	}
	const mb = `"x".repeat(1024 * 1024)`
	for _, c := range []struct{ src, want string }{
		{`store("k", new Map([[1, 2]]))`, `TypeError: a Map cannot be stored: store [...map], and load it with new Map(load(key))`},
		{`store("k", {rows: new Set([1])})`, `TypeError: a Set cannot be stored: store [...set], and load it with new Set(load(key))`},
		{`store("k", tools)`, ``}, // null for a prototype, and nothing in it here
		{`store("k", [tools.nothing])`, ``},
		{`store("k", (async () => 1)())`, `TypeError: a promise cannot be stored: await it first`},
		{`store("k", {f() {}})`, `TypeError: a function cannot be stored: store data only`},
		{`store("k", [Symbol("s")])`, `TypeError: a symbol cannot be stored: store data only`},
		{`store("k", 1n)`, `TypeError: a BigInt cannot be stored: store String(n)`},
		{`store("k", {avg: 0 / 0})`, `TypeError: NaN cannot be stored: store null, or a string`},
		{`store("k", 1 / 0)`, `TypeError: Infinity cannot be stored: store null, or a string`},
		{`store("k", /a/)`, `TypeError: a RegExp cannot be stored: store a plain object with what you need of it`},
		{`class Row { n = 1 }; store("k", new Row())`, `TypeError: a Row cannot be stored: store a plain object with what you need of it`},
		{`store("k")`, `TypeError: store("k"): there is no value, it is undefined`},
		{`store({}, 1)`, `TypeError: the key is a string: store(key, value), load(key)`},
		{`store("", 1)`, `TypeError: the key is a string: store(key, value), load(key)`},
		{`load()`, `TypeError: the key is a string: store(key, value), load(key)`},
		{`const a = {}; a.a = a; store("k", a)`, `TypeError: Converting circular structure to JSON`},
		{`store("k".repeat(201), 1)`, `RangeError: store("` + strings.Repeat("k", 201) + `"): the key is 201 bytes long, more than 200`},
		{`store("another", 1)`, `RangeError: store("another"): there are 100 keys, and no more can be: put several values in one object, under one key`},
		{`store("k", ` + mb + `.repeat(4))`, `RangeError: store("k"): the value is 4 MB as JSON, more than 4 MB: store only the fields you need`},
	} {
		if err := with(t, s, `store("k", "before")`).Err; err != nil {
			t.Fatal(err)
		}
		err := with(t, s, c.src).Err
		if got := first(err); got != c.want {
			t.Errorf("%s\n gave %s\n want %s", c.src, got, c.want)
		}
		if c.want != "" {
			if out := with(t, s, `return load("k")`); shown(out) != "before" {
				t.Errorf("after %s, k is %q", c.src, shown(out))
			}
		}
	}

	// All of it together: what is there is said, and null makes room.
	s = new(codemode.Store)
	out := with(t, s, `const a = `+mb+`.repeat(4).slice(2); for (const k of ["a", "b", "c", "d"]) store(k, a); store("e", 1)`)
	want := `RangeError: store("e"): 16.0 MB would be stored in all, more than 16 MB. Make room: store(key, null) for what you are done with. There is "a" (4 MB), "b" (4 MB), "c" (4 MB), "d" (4 MB)`
	if got := first(out.Err); got != strings.Replace(want, "16.0", "16", 1) || len(out.Stored) != 4 {
		t.Errorf("a fifth: %s; stored %v", got, out.Stored)
	}
	if out := with(t, s, `store("a", load("a"))`); out.Err != nil { // in its own place
		t.Errorf("the same again: %v", out.Err)
	}
	if out := with(t, s, `store("b", null); store("e", 1); return [load("b"), load("e")]`); out.Err != nil || shown(out) != "[null,1]" {
		t.Errorf("with room: %q, %v", shown(out), out.Err)
	}
}

// first is the first line of err, "" if there is none.
func first(err error) string {
	if err == nil {
		return ""
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}

// TestStoreTooDeep: a value that could be written, but not read back, is
// refused when it is stored.
func TestStoreTooDeep(t *testing.T) {
	const deep = `let a = 1; for (let i = 0; i < %d; i++) a = [a]; store("k", a); let b = load("k"), n = 0; while (Array.isArray(b)) { b = b[0]; n++ } return n`
	s := new(codemode.Store)
	levels := func(n int) codemode.Outcome { // the time writing one takes grows with the square of n
		return codemode.Run(t.Context(), codemode.Script{Source: fmt.Sprintf(deep, n), Store: s, Limits: codemode.Limits{Busy: time.Minute}})
	}
	if out := levels(3000); out.Err != nil || shown(out) != "3000" {
		t.Errorf("3,000 levels: %q, %v", shown(out), out.Err)
	}
	if out := levels(10001); first(out.Err) != `RangeError: store("k"): the value has too many levels, one in the other, to be read back` {
		t.Errorf("10,001 levels: %v", out.Err)
	}
}

// TestStoreMissed: load says undefined, and the outcome which keys had
// nothing; not those the script stored in the end.
func TestStoreMissed(t *testing.T) {
	s := new(codemode.Store)
	out := with(t, s, `
		const seen = load("seen") ?? []; load("Orders"); load("Orders"); load("totals");
		store("seen", [...seen, 1])`)
	if out.Err != nil || !slices.Equal(out.Missed, []string{"Orders", "totals"}) {
		t.Errorf("missed %q, %v", out.Missed, out.Err)
	}
	// Taken half way, a script may store it yet.
	synctest.Test(t, func(t *testing.T) {
		c := codemode.Start(t.Context(), codemode.Script{Store: new(codemode.Store), Tools: []codemode.Tool{slow},
			Source: `load("a"); load("b"); store("c", 1); await tools.slow("20s"); store("a", 2)`})
		if _, out, over := look(t, c, 10*time.Second); over || out.Missed != nil || fmt.Sprint(out.Stored) != `["c" (1 B)]` {
			t.Errorf("half way: over %v, missed %q, stored %v", over, out.Missed, out.Stored)
		}
		if _, out, over := look(t, c, time.Minute); !over || !slices.Equal(out.Missed, []string{"b"}) || fmt.Sprint(out.Stored) != `["a" (1 B)]` {
			t.Errorf("at the end: over %v, missed %q, stored %v", over, out.Missed, out.Stored)
		}
	})
}

// TestStoreAtOnce: what a script stores is there for one that runs beside
// it, and stays if the script fails, or is stopped. Two that write under
// two keys do not undo each other's.
func TestStoreAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := new(codemode.Store)
		start := func(src string) *codemode.Cell {
			return codemode.Start(t.Context(), codemode.Script{Store: s, Tools: []codemode.Tool{slow}, Source: src})
		}
		a := start(`store("a", "began"); await tools.slow("10s"); store("a", "half"); await tools.slow("10s"); store("a", "done")`)
		b := start(`text(load("a")); await tools.slow("15s"); store("b", 1); text(load("a")); throw "enough"`)
		synctest.Wait()
		if got, _, _ := look(t, b, 0); got != "began" && got != "undefined" { // whichever ran first
			t.Errorf("at the start b read %q", got)
		}
		if got, out, over := look(t, b, time.Hour); got != "half" || !over || first(out.Err) != "enough" {
			t.Errorf("at 15 s b read %q, over %v, %v", got, over, out.Err)
		}
		a.Stop(fmt.Errorf("stopped"))
		<-a.Over()
		if out := with(t, s, `return [load("a"), load("b")]`); shown(out) != `["half",1]` {
			t.Errorf("after one failed and one was stopped: %s", shown(out))
		}
		time.Sleep(time.Hour) // for the call of a's to end
	})
}
