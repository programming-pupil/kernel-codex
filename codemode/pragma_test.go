package codemode_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codemode"
)

// TestReadPragma: what the first line of a script asks for; and that a line
// that means to, and gets it wrong, is an error. Lesson 72.
func TestReadPragma(t *testing.T) {
	const fields = "exec pragma must be a JSON object with"
	const numbers = "exec pragma fields `yield_time_ms` and `max_output_tokens` must be non-negative safe integers"
	for src, want := range map[string]string{
		"text(1)": "- -",
		"// @exec: {\"yield_time_ms\": 120000, \"max_output_tokens\": 500}\ntext(1)": "120000 500",
		"  // @exec: {\"yield_time_ms\": 0} \r\ntext(1)":                             "0 -",
		"// @exec: {\"max_output_tokens\": null}\ntext(1)":                           "- -",
		"// @exec: {}\ntext(1)":                                                      "- -",
		"\n// @exec: {\"yield_time_ms\": 1}\ntext(1)":                                "- -", // not the first line
		"// exec: {\"yield_time_ms\": 1}\ntext(1)":                                   "- -", // a comment like any other
		"// @exec: {\"yield_time_ms\": 1}\n \n":                                      "exec pragma must be followed by JavaScript source",
		"// @exec: {\"yield_time_ms\": 1} text(1)":                                   "exec pragma must be followed by JavaScript source",
		"// @exec:\ntext(1)":                                                         fields,
		"// @exec: yield_time_ms=1\ntext(1)":                                         fields,
		"// @exec: null\ntext(1)":                                                    fields,
		"// @exec: [1]\ntext(1)":                                                     fields,
		"// @exec: {\"yield_time_ms\": 1} {}\ntext(1)":                               fields,
		"// @exec: {\"yield_time\": 1}\ntext(1)":                                     "exec pragma only supports `yield_time_ms` and `max_output_tokens`; got `yield_time`",
		"// @exec: {\"Yield_time_ms\": 1}\ntext(1)":                                  "exec pragma only supports `yield_time_ms` and `max_output_tokens`; got `Yield_time_ms`",
		"// @exec: {\"yield_time_ms\": -1}\ntext(1)":                                 numbers,
		"// @exec: {\"yield_time_ms\": 1.5}\ntext(1)":                                numbers,
		"// @exec: {\"yield_time_ms\": \"10s\"}\ntext(1)":                            numbers,
		"// @exec: {\"max_output_tokens\": 1e300}\ntext(1)":                          numbers,
		"// @exec: {\"yield_time_ms\": 9007199254740992}\n1;":                        numbers,
	} {
		a, err := codemode.ReadPragma(src)
		got := said(a.YieldTimeMS) + " " + said(a.MaxOutputTokens)
		if err != nil {
			got = err.Error()
		}
		if got != want && (err == nil || !strings.HasPrefix(got, want)) {
			t.Errorf("%q\ngave %s\nwant %s", src, got, want)
		}
	}
}

func said[N uint | uint64](n *N) string {
	if n == nil {
		return "-"
	}
	return fmt.Sprint(*n)
}
