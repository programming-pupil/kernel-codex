package codemode_test

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// run runs src with small limits, and returns what it showed, a line for
// each, and what went wrong.
func run(t *testing.T, src string) (string, error) {
	t.Helper()
	out := codemode.Run(t.Context(), codemode.Script{Source: src, Limits: codemode.Limits{Busy: 2 * time.Second}})
	return shown(out), out.Err
}

func shown(out codemode.Outcome) string {
	var lines []string
	for _, p := range out.Shown {
		lines = append(lines, p.Text+p.ImageURL)
	}
	return strings.Join(lines, "\n")
}

// TestShows: what text(), image() and return make of a value.
func TestShows(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`text("two\nlines")`, "two\nlines"},
		{`text(1); text(null); text(undefined); text(true)`, "1\nnull\nundefined\ntrue"},
		{`text({a: [1, "x"], b: {c: null}})`, `{"a":[1,"x"],"b":{"c":null}}`},
		{`text(new Map([["a", 1]])); text({s: new Set([1, 2])})`, `[["a",1]]` + "\n" + `{"s":[1,2]}`},
		{`text(new Error("no")); text({e: new TypeError("no")})`, "Error: no\n" + `{"e":"TypeError: no"}`},
		{`text(10n ** 20n); text({n: 1n})`, `100000000000000000000` + "\n" + `{"n":"1"}`},
		{`const o = {}; o.o = o; try { text(o) } catch (e) { text(e.name) }`, "TypeError"},
		{`return {total: 3}`, `{"total":3}`},
		{`text("a"); return "b"`, "a\nb"},
		{`text("a"); exit(); text("b")`, "a"},
		{`try { exit() } catch (e) { text("caught") } finally { text("finally") }`, ""},
		{`await null; text("after")`, "after"},
		{`const [a, b] = await Promise.all([1, Promise.resolve(2)]); text(a + b)`, "3"},
		{`image("data:image/png;base64,QQ==")`, "data:image/png;base64,QQ=="},
		{`image({image_url: "data:image/png;base64,QQ=="})`, "data:image/png;base64,QQ=="},
		{`image({images: [{image_url: "data:image/png;base64,QQ=="}, "data:image/png;base64,Qg=="]})`,
			"data:image/png;base64,QQ==\ndata:image/png;base64,Qg=="},
		{`// a comment to end with`, ""},
	} {
		if got, err := run(t, tc.src); got != tc.want || err != nil {
			t.Errorf("%s\nshowed %q, %v; want %q", tc.src, got, err, tc.want)
		}
	}
}

// TestSaysWhereItWentWrong: the words of the error, and the lines as the
// model counts them.
func TestSaysWhereItWentWrong(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"text('kept')\nconst o = {}\ntext(o.items.map(x => x))", "TypeError: Cannot read property 'map' of undefined or null\n    at line 3, column 8"},
		{"const f = () => {\n  throw new Error('no')\n}\nf()", "Error: no\n    at line 2, column 9\n    at line 4, column 2"},
		{"throw new Error('no')", "Error: no\n    at line 1, column 7"},
		{"await null\nthrow new Error('no')", "Error: no\n    at line 2, column 7"},
		{"throw 'only words'", "only words"},
		{"throw {code: 7}", `{"code":7}`},
		{"nothing()", "ReferenceError: nothing is not defined\n    at line 1, column 8"},
		{"total = 1", "ReferenceError: total is not defined\n    at line 1, column 1"},
		{"await Promise.reject(new Error('no'))", "Error: no\n    at line 1, column 22"},
		{"const a = 1\nconst b = ;", "SyntaxError: Unexpected token ;\n    at line 2, column 11"},
		{"const b = ;", "SyntaxError: Unexpected token ;\n    at line 1, column 11"},
		{"if (true) {", "SyntaxError: the script ends too soon, something is not closed"},
		{"}); text('out'); (() => {", "SyntaxError: Unexpected token }"},
		{"  \n", "the script is empty"},
		{"await new Promise(() => {})", "the script waits for a promise that nothing will ever settle: no call is running"},
		{"text(Promise.resolve(1))", "TypeError: this is a promise, not its value yet: await it first\n    at line 1, column 5"},
		{"image('https://example.com/cup.png')", "TypeError: image() takes a picture as a tool gave it, or a data:image/ URL; nothing is fetched from the web\n    at line 1, column 6"},
		{"text({toJSON() { throw 1 }})", "1"},
		{"const e = new Error('no'); Object.defineProperty(e, 'stack', {get() { throw 1 }}); throw e", "the script threw something that cannot be shown"},
		{"throw {toJSON() { throw 1 }}", "the script threw something that cannot be shown"},
	} {
		_, err := run(t, tc.src)
		var wrong *codemode.ScriptError
		if !errors.As(err, &wrong) || err.Error() != tc.want {
			t.Errorf("%s\ngave %v\nwant %s", tc.src, err, tc.want)
		}
	}
	if got, _ := run(t, "text('kept')\nnothing()"); got != "kept" {
		t.Errorf("showed %q, want what came before the error too", got)
	}
}

// TestFindsOnlyTheLanguage: all a script finds, by name. A name more is a
// way out, till someone has looked at it.
func TestFindsOnlyTheLanguage(t *testing.T) {
	got, err := run(t, "return Object.getOwnPropertyNames(globalThis).sort().join(' ')")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields(`AggregateError Array BigInt Boolean Date Error EvalError Infinity JSON Map Math NaN Number Object
		Promise Proxy RangeError ReferenceError Reflect RegExp Set String Symbol SyntaxError TypeError URIError WeakMap WeakSet
		clearTimeout decodeURI decodeURIComponent encodeURI encodeURIComponent escape exit globalThis image isFinite isNaN load notify parseFloat
		parseInt setTimeout store text tools undefined unescape yield_control`) // Lesson 72: clearTimeout, setTimeout, yield_control; 73: load, notify, store
	slices.Sort(want)
	if got != strings.Join(want, " ") {
		t.Errorf("a script finds\n%s\nwant\n%s", got, strings.Join(want, " "))
	}
}

// TestNoWayOut: what one would try to get at more.
func TestNoWayOut(t *testing.T) {
	for _, src := range []string{
		"return require('fs')", "return process.env", "return await fetch('https://example.com')",
		"return (() => {}).constructor('return 1')()", "return (async () => {}).constructor('return 1')()",
		"return (function* () {}).constructor('yield 1')()", "return eval('1')", "return new Function('return 1')()",
		"return text.constructor('return 1')()",
	} {
		if got, err := run(t, src); err == nil {
			t.Errorf("%s gave %q", src, got)
		}
	}
	// text is a function, and what hangs on it is a function's: nothing of Go's.
	got, err := run(t, "return [Object.getOwnPropertyNames(text).sort(), Object.getOwnPropertyNames(exit).sort()]")
	if err != nil || strings.Contains(got, "Call") {
		t.Errorf("text and exit have %s, %v", got, err)
	}
	// tools has the tools, and nothing else.
	if got, err := run(t, "return [typeof tools.toString, Object.keys(tools)]"); got != `["undefined",[]]` || err != nil {
		t.Errorf("tools has %s, %v", got, err)
	}
	// Nothing of one script is there for the next.
	if got, err := run(t, "globalThis.left = 1; String.prototype.trim = 1; return left"); got != "1" || err != nil {
		t.Fatal(got, err)
	}
	if got, err := run(t, "return typeof left + ' x '.trim()"); got != "undefinedx" || err != nil {
		t.Errorf("the next script found %q, %v", got, err)
	}
}

// TestNoSourceMap: goja reads a map of where the script's lines came from,
// if a comment names one, a file of this machine too. The map here says
// line 1 is line 9.
func TestNoSourceMap(t *testing.T) {
	m := base64.StdEncoding.EncodeToString([]byte(`{"version":3,"sources":["x"],"names":[],"mappings":"AAQA"}`))
	for _, src := range []string{
		"nothing()\n//# sourceMappingURL=data:application/json;base64," + m,
		"nothing()})()\n//# sourceMappingURL=data:application/json;base64," + m,
	} {
		if _, err := run(t, src); err == nil || strings.Contains(err.Error(), "line 9") {
			t.Errorf("%s\ngave %v, want line 1, or no script", src, err)
		}
	}
}

// TestStopsAtItsLimits: scripts that would never end, or take all there
// is. None may hold Run up, or end the program.
func TestStopsAtItsLimits(t *testing.T) {
	const compute = "computed for"
	short := codemode.Limits{Busy: 300 * time.Millisecond}
	small := codemode.Limits{Memory: 32 << 20, Busy: time.Minute}
	for _, tc := range []struct{ src, want string }{
		{"while (true) {}", compute},
		{"while (true) { try { while (true) {} } catch {} }", compute},
		{"try { while (true) {} } finally { while (true) {} }", compute},
		{"while (true) await null", compute},
		{"const f = () => Promise.resolve().then(f); await f()", compute},
		{"const a = []; while (true) a.push(new Array(1000).fill(7))", "MB of memory"},
		{"let s = 'x'; while (true) s += s", "MB of memory"},
		{"let a = []; while (true) a = [a]", "MB of memory"},
		{"throw {toJSON() { while (true) {} }}", "cannot be shown"},
		{"text({toJSON() { while (true) {} }})", compute},
		{"const f = () => f(); f()", "called itself too many times"},
		{"const f = () => [1].map(f); f()", "called itself too many times"},
		{"const o = {get x() { return this.x }}; o.x", "called itself too many times"},
		{"'x'.repeat(2 ** 40)", "RangeError: repeat: the string would be longer than"},
		{"let n = 1; 'x'.repeat({valueOf: () => n *= 2 ** 40})", "RangeError: repeat: the string would be longer than"},
		{"''.padEnd(2 ** 40)", "RangeError: padEnd: the string would be longer than"},
		{"new Array(2 ** 32 - 1).fill(0)", "RangeError: fill: the array would be longer than"},
		{"new Array(2 ** 32 - 1).join('x')", "RangeError: join: the array would be longer than"},
		{"Array.from({length: 2 ** 32})", "RangeError: from: the array would be longer than"},
		{"new ArrayBuffer(2 ** 40)", "ArrayBuffer is not defined"},
		{"new Uint8Array(2 ** 40)", "Uint8Array is not defined"},
		{strings.Repeat("(", 60_000), "SyntaxError"},
		{strings.Repeat("x", 100_001), "the script is 100001 bytes long"},
	} {
		start := time.Now()
		limits := small
		if tc.want == compute || tc.want == "cannot be shown" {
			limits = short
		}
		out := codemode.Run(t.Context(), codemode.Script{Source: tc.src, Limits: limits})
		if out.Err == nil || !strings.Contains(out.Err.Error(), tc.want) {
			t.Errorf("%.60s\nended with %v, want %q", tc.src, out.Err, tc.want)
		}
		if took := time.Since(start); took > limits.Busy+10*time.Second {
			t.Errorf("%.60s\ntook %v", tc.src, took)
		}
	}
	// A string of a usual size is not too long.
	if got, err := run(t, "return 'ab'.repeat(3) + 'x'.padStart(3, '-') + Array.from({length: 3}, (_, i) => i).join('')"); got != "ababab--x012" || err != nil {
		t.Errorf("got %q, %v", got, err)
	}
}

// TestDoesNotWaitForWhatCannotStop: a regular expression that tries every
// way there is, goja cannot stop. Run goes on without it.
func TestDoesNotWaitForWhatCannotStop(t *testing.T) {
	start := time.Now()
	out := codemode.Run(t.Context(), codemode.Script{
		Source: "text('before'); /^(?=(a+)+$)/.test('a'.repeat(27) + 'b'); text('after')",
		Limits: codemode.Limits{Busy: 100 * time.Millisecond},
	})
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Run took %v", took)
	}
	if got := shown(out); got != "before" || out.Err == nil {
		t.Errorf("showed %q, %v; want what came before", got, out.Err)
	}
}

// TestStopsWithTheTurn: ctx ends while the script computes, and Run returns
// with what there was.
func TestStopsWithTheTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := codemode.Run(ctx, codemode.Script{
		Source: "text('before'); tools.soon(); while (true) {}",
		Tools: []codemode.Tool{{Name: "soon", Call: func(context.Context, string) func() codemode.Reply {
			time.AfterFunc(20*time.Millisecond, cancel)
			return func() codemode.Reply { return codemode.Reply{} }
		}}},
	})
	if got := shown(out); got != "before" || !errors.Is(out.Err, context.Canceled) {
		t.Errorf("showed %q, %v", got, out.Err)
	}
}

// TestShownLimit: so much text; what goes beyond is left out of the middle,
// and counted. Lesson 72: before it, only the start was kept.
func TestShownLimit(t *testing.T) {
	const pic = "data:image/png;base64,AA=="
	for src, want := range map[string]struct {
		shown           string
		omitted, unkept int
	}{
		"text('1234'); text('678')": {"1234\n678", 0, 0}, // as much as there may be
		"text('123456789')":         {"1234\n[… 1 bytes left out …]\n6789", 1, 0},
		"text('四个字啊'); text('x'); for (let i = 0; i < 5; i++) text('abc')": {"四\n[… 26 bytes left out …]\nc\nabc", 26, 0},
		"text('四'.repeat(9))":                                                              {"四\n[… 21 bytes left out …]\n四", 21, 0},
		"for (let i = 0; i < 100000; i++) text(i % 10)":                                    {"0\n1\n\n[… 199991 bytes left out …]\n\n8\n9", 199991, 0},
		"for (let i = 0; i < 100000; i++) text('')":                                        {"\n\n\n\n\n[… 99991 bytes left out …]\n\n\n\n\n", 99991, 0},
		"text('123456789'); image('" + pic + "'); text('123456789')":                       {"1234\n[… 10 bytes left out …]\n" + pic + "\n6789", 10, 0},
		"text('ab'); for (let i = 0; i < 22; i++) image('" + pic + "'); text('123456789')": {"ab\n" + strings.Repeat(pic+"\n", 20) + "12\n[… 3 bytes left out …]\n6789", 3, 2},
	} {
		out := codemode.Run(t.Context(), codemode.Script{Source: src, Limits: codemode.Limits{Shown: 8, Busy: time.Minute}}) // a hundred thousand lines, under -race
		if got := shown(out); got != want.shown || out.Omitted != want.omitted || out.Unkept != want.unkept || out.Err != nil {
			t.Errorf("%.70s\nshowed %q, omitted %d, %d pictures, %v; want %+v", src, got, out.Omitted, out.Unkept, out.Err, want)
		}
	}
}

// TestAllTools: ALL_TOOLS is there if the tools have something to read, and
// made once, if the script says so. Lesson 71.
func TestAllTools(t *testing.T) {
	asked := 0
	ts := []codemode.Tool{{Name: "a", Doc: func() string { asked++; return "// The\u2028first.\ntools.a(): \"x\"" }}, {Name: "b"},
		{Name: "c", Doc: func() string { return "tools.c()" }}}
	for _, tc := range []struct {
		src, want string
		asked     int
	}{
		{"text(1)", "1", 0},
		{"text(typeof ALL_TOOLS); text(ALL_TOOLS); ALL_TOOLS.length = 1; text(ALL_TOOLS.length)",
			"object\n" + `[{"name":"a","description":"// The\u2028first.\ntools.a(): \"x\""},{"name":"c","description":"tools.c()"}]` + "\n1", 1},
		{"try { ALL_TOOLS = 1 } catch (e) { text(e.name) }; const ALL = ALL_TOOLS; text(ALL.map(t => t.name))", "TypeError\n" + `["a","c"]`, 1},
		{"const ALL_TOOLS = 7; text(ALL_TOOLS)", "7", 0},
	} {
		asked = 0
		out := codemode.Run(t.Context(), codemode.Script{Source: tc.src, Tools: ts})
		if got := strings.ReplaceAll(shown(out), "\u2028", "\\u2028"); got != tc.want || out.Err != nil || asked != tc.asked {
			t.Errorf("%s\nshowed %s, %v, asked %d times; want %s, %d", tc.src, got, out.Err, asked, tc.want, tc.asked)
		}
	}
}
