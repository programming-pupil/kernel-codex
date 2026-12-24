package codemode_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dop251/goja"
)

// Lesson 70: what kcodex counts on from the engine, one test each. goja
// has no releases; a newer commit of it goes in only if these still pass.

// TestEngineReachesNothing: an engine fresh out of the box has the
// language, and no way out of it.
func TestEngineReachesNothing(t *testing.T) {
	for _, src := range []string{
		"require('fs')", "process.env.HOME", "fetch('https://example.com')", "console.log(1)",
		"setTimeout(() => {}, 1)", "Deno.readTextFileSync('/etc/hosts')", "globalThis.open('x')",
	} {
		if v, err := goja.New().RunString(src); err == nil {
			t.Errorf("%s gave %v, want an error: there is no such thing", src, v)
		}
	}
	if _, err := goja.New().RunString("import('fs')"); err == nil {
		t.Error("import('fs') ran")
	}
}

// TestEngineStops: a script that never ends stops when it is told to from
// another goroutine, and cannot catch that.
func TestEngineStops(t *testing.T) {
	for _, src := range []string{
		"while (true) {}",
		"while (true) { try { while (true) {} } catch (e) {} }",
		"try { while (true) {} } finally { while (true) {} }",
		"(async () => { while (true) await null })()",
	} {
		r := goja.New()
		defer time.AfterFunc(20*time.Millisecond, func() { r.Interrupt("enough") }).Stop()
		_, err := r.RunString(src)
		var stopped *goja.InterruptedError
		if !errors.As(err, &stopped) || stopped.Value() != "enough" {
			t.Errorf("%s ended with %v, want it interrupted", src, err)
		}
	}
}

// TestEngineStackLimit: a function that calls itself for ever is an error,
// not the end of the program.
func TestEngineStackLimit(t *testing.T) {
	r := goja.New()
	r.SetMaxCallStackSize(100)
	_, err := r.RunString("function f() { return f() } f()")
	var over *goja.StackOverflowError
	if !errors.As(err, &over) {
		t.Errorf("got %v, want a stack overflow", err)
	}
}

// TestEngineAwaits: async functions run, and a promise a Go function gave
// out is settled from Go.
func TestEngineAwaits(t *testing.T) {
	r := goja.New()
	p, resolve, _ := r.NewPromise()
	if err := r.Set("later", func(goja.FunctionCall) goja.Value { return r.ToValue(p) }); err != nil {
		t.Fatal(err)
	}
	v, err := r.RunString("(async () => (await later()).toUpperCase())()")
	if err != nil {
		t.Fatal(err)
	}
	got := v.Export().(*goja.Promise)
	if got.State() != goja.PromiseStatePending {
		t.Fatalf("the script did not wait: %v", got.State())
	}
	if err := resolve("done"); err != nil {
		t.Fatal(err)
	}
	if got.State() != goja.PromiseStateFulfilled || got.Result().String() != "DONE" {
		t.Errorf("got %v, %v; want DONE", got.State(), got.Result())
	}
}

// TestEngineKeepsLines: an error says the line it was thrown at.
func TestEngineKeepsLines(t *testing.T) {
	_, err := goja.New().RunScript("exec", "const a = 1\nconst b = 2\nthrow new Error('no')")
	if err == nil || !strings.Contains(err.Error(), "exec:3:") {
		t.Errorf("got %v, want it to name line 3", err)
	}
}
