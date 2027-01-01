package remember

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/execpolicy"
)

func TestVeil(t *testing.T) {
	for line, want := range map[string]string{
		"curl -H 'Authorization: Bearer abcdefghij0123456789' https://x.test": "curl -H 'Authorization: Bearer …' https://x.test",
		"OPENAI_API_KEY=sk-madeup0123456789abcdef make test":                  "OPENAI_API_KEY=… make test",
		"echo sk-madeup0123456789abcdef":                                      "echo …",
		"npm publish --otp 123456":                                            "npm publish --otp …",
		"npm publish --token 'a b' --tag next":                                "npm publish --token … --tag next",
		"mysql --password=hunter2 shop":                                       "mysql --password=… shop",
		"DB_PASSWORD=\"x y\" ./run.sh":                                        "DB_PASSWORD=… ./run.sh",
		"git clone https://me:hunter2@git.test/shop":                          "git clone https://me:…@git.test/shop",
		"aws s3 ls AKIAABCDEFGHIJKLMNOP":                                      "aws s3 ls …",
		"curl -d '{\"token\": \"abc\"}' https://x.test":                       "curl -d '{\"token\": …}' https://x.test",
		"mysql '--password=it is' shop":                                       "mysql '--password=…' shop",
		"mysql '--password=it'\\''s' shop":                                    "mysql '--password=…' shop",
		"mysql \"--password=say \\\"it\\\" now\" shop":                        "mysql \"--password=…\" shop",
		"mysql --password=it\\'s' a b' shop":                                  "mysql --password=… shop",
		"npm publish --otp 'a'\\''b' --tag next":                              "npm publish --otp … --tag next",
		"DB_PASSWORD=a\\ b ./run.sh":                                          "DB_PASSWORD=… ./run.sh",
		"make test":                                                           "make test",
		"git commit -m 'rename the token endpoint'":                           "git commit -m 'rename the token endpoint'",
		"go test -run TestToken ./auth":                                       "go test -run TestToken ./auth",
		"git log --author=me@shop.test":                                       "git log --author=me@shop.test",
		"cat secrets/readme.md":                                               "cat secrets/readme.md",
	} {
		if got := Veil(line); got != want {
			t.Errorf("%s: %s, want %s", line, got, want)
		}
	}
}

// TestKeyed: what has a key in the words that would be kept is not kept, and what was, before that was so, lets nothing run.
// A name that has such a word in it is only a name, and what stands behind the words that are kept is none of the rule's.
func TestKeyed(t *testing.T) {
	const why = "there may be a key in it"
	for args, want := range map[string]string{
		"sh|tools/up.sh|--token=made-up-1": "", "sh|tools/up.sh|--token|made-up-1": "", "sh|tools/up.sh|--api-key|it's": "", "sh|tools/up.sh|--password=a b": "", "sh|tools/up.sh|sk-made0up0123456789": "", "sh|tools/up.sh|https://me:made-up@shop.test/": "",
		"python3|tools/db.py|--otp|123456": "",
		"make|test":                        "make test", "go|test|-run|TestToken": "go test", "npm|run|token-refresh": "npm run token-refresh", "sh|tools/token.sh|refresh": "sh tools/token.sh refresh", "make|secrets": "make secrets", "sh|tools/up.sh|--tokens": "sh tools/up.sh --tokens",
		"git|commit|-m|password=made-up": "git commit", "touch|token.txt": "touch",
	} {
		words := strings.Split(args, "|")
		c, got := Known.Cut(words)
		if want == "" && (got != why || c.Words != nil) || want != "" && (got != "" || strings.Join(c.Words, " ") != want) {
			t.Errorf("%q: kept %q, %s", words, c.Words, got)
		}
		old := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule(words)}}
		if _, ok := Known.Allowed(old, words, args); ok != slices.Equal(c.Words, words) || Known.Whole(old.Rules[0]) != ok {
			t.Errorf("%q, kept as it is: runs %v, whole %v", words, ok, !ok)
		}
	}
}
