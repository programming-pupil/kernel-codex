package codemode_test

import (
	"strings"
	"testing"
)

// TestFlatHasABottom: flattening an array that holds itself is an error.
// Before Lesson 74 it was the end of the program: Go ends one whose stack
// has grown to 1 GB, and recover does not see that. The rest of flat is as
// it was.
func TestFlatHasABottom(t *testing.T) {
	for src, want := range map[string]string{
		"return [1, [2, [3, [4]]]].flat()":                                              "[1,2,[3,[4]]]",
		"return [1, [2, [3, [4]]]].flat(2)":                                             "[1,2,3,[4]]",
		"return [1, [2, [3, [4]]]].flat('2')":                                           "[1,2,3,[4]]",
		"return [1, [2, [3, [4]]]].flat(Infinity)":                                      "[1,2,3,4]",
		"return [[1, [2]], NaN === NaN].flat(NaN)":                                      "[[1,[2]],false]",
		"return [1, [2]].flat(-1)":                                                      "[1,[2]]",
		"let a = 7; for (let i = 0; i < 900; i++) a = [a]; return a.flat(Infinity)":     "[7]",
		"const a = [1]; a.push(a); return a.flat().length":                              "3",
		"const a = []; a.push(a); return a.flat(Infinity)":                              "RangeError: flat: more than 1000 arrays",
		"let a = 7; for (let i = 0; i < 1100; i++) a = [a]; return a.flat(Infinity)":    "RangeError: flat: more than 1000 arrays",
		"let a = 7; for (let i = 0; i < 1100; i++) a = [a]; return a.flat(1050).length": "RangeError: flat: more than 1000 arrays",
	} {
		got, err := run(t, src)
		if err != nil {
			got = err.Error()
		}
		if !strings.HasPrefix(got, want) {
			t.Errorf("%s\ngave %.200q, want %q", src, got, want)
		}
	}
}
