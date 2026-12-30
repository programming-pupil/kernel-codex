package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// costing is an answer the server counts input and output tokens of.
func costing(text string, input, output int) modeltest.Reply {
	r := modeltest.Answer(text)
	r.Events[len(r.Events)-1] = codexapi.Completed{ResponseID: "r", ServiceTier: "default",
		Usage: &codexapi.Usage{InputTokens: input, OutputTokens: output, TotalTokens: input + output}}
	return r
}

// TestSessionsUsage: what exec says as it ends, and what sessions usage says of
// the session after: resumed, two turns rolled back; and of a fork of it.
func TestSessionsUsage(t *testing.T) {
	configHome(t, `
[features]
auto_compaction = false
[model_providers.mine]
name = "Mine"
base_url = "http://127.0.0.1:1/v1"
[model_providers.mine.model_prices."house"]
input = 1
output = 2
`, "")
	useModel(t, modeltest.New(t, costing("一。", 1_000_000, 100_000), modeltest.Answer("二。"), costing("三。", 100_000, 0),
		costing("四。", 1_000_000, 1_000_000)))
	workDir(t)
	kcodex := func(args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if code := run(args, &out, &errs); code != 0 {
			t.Fatalf("%q: exit code %d, stderr %s", args, code, errs.String())
		}
		if args[0] == "exec" {
			return errs.String()
		}
		return out.String()
	}
	ends := func(what, said, want string) {
		t.Helper()
		said = regexp.MustCompile(`about [\d,]+ tokens in, \d+ out`).ReplaceAllString(said, "about N")
		if !strings.HasSuffix(said, want) {
			t.Errorf("%s:\n%s\nwant it to end with\n%s", what, said, want)
		}
	}
	said := kcodex("exec", "第一轮")
	id := sessionID.FindStringSubmatch(said)[1]
	ends("the first run", said, `
tokens used: 1,100,000 = input 1,000,000 - cached 0 + output 100,000
cost: $0.2750 for 1 request
`) // over 272,000 tokens: $0.20 and $0.75 the million
	ends("the second", kcodex("exec", "resume", id, "第二轮"), `
cost: not known
  not in it: 1 request with no usage (1 not reported), about N
session: $0.2750 for 1 request
  not in it: 1 request with no usage (1 not reported), about N
`)
	ends("the third, elsewhere", kcodex("exec", "resume", "-c", "model_provider=mine", "-m", "gpt-6-luna", id, "第三轮"), `
tokens used: 100,000 = input 100,000 - cached 0 + output 0
cost: not known
  not in it: 1 request, no price for gpt-6-luna at mine
session: $0.2750 for 1 request
  not in it: 1 request, no price for gpt-6-luna at mine
  not in it: 1 request with no usage (1 not reported), about N
`)
	kcodex("sessions", "rollback", "-turns", "2", id)
	said = kcodex("exec", "fork", "-c", "model_provider=mine", "-m", "house", id, "第四轮")
	ends("the fork", said, "\ncost: $3.00 for 1 request\n")
	fork := sessionID.FindStringSubmatch(said)[1]

	said = kcodex("sessions", "usage", "-requests", id)
	for _, want := range []string{
		`(?m)^session ` + id + `$`,
		`(?m)^ +1 +1 +turn +gpt-6-luna +default +1,000,000 +0 +0 +100,000 +\$0\.2750$`,
		`(?m)^ +2 +2 +turn +gpt-6-luna +- +~1,100,\d{3} +0 +0 +~\d+ +not reported, rolled back$`,
		`(?m)^ +3 +3 +turn +gpt-6-luna +default +100,000 +0 +0 +0 +no price, rolled back$`,
		`(?m)^ +gpt-6-luna at mine +default +1 +100,000 +0 +0 +0 +no price$`,
		`(?m)^ +gpt-6-luna \(long\) +default +1 +1,000,000 +0 +0 +100,000 +\$0\.2750$`,
		`(?m)^in all: \$0\.2750 for 1 request\n  not in it: 1 request, no price for gpt-6-luna at mine\n  not in it: 1 request with no usage`,
	} {
		if !regexp.MustCompile(want).MatchString(said) {
			t.Errorf("usage of the session:\n%s\nno %s", said, want)
		}
	}
	if said = kcodex("sessions", "usage", fork); !strings.Contains(said, "\nin all: $3.00 for 1 request\nOpenAI's") {
		t.Errorf("usage of the fork:\n%s", said)
	}
}
