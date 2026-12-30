package quota

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

var openAI = Place{Name: "OpenAI", OpenAI: true}

// TestExplain: what each refusal comes to, in words.
func TestExplain(t *testing.T) {
	reset := noon.Add(70 * time.Minute)
	for _, c := range []struct {
		name string
		err  error
		want []string
	}{
		{"nothing said of how long", &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded"}, []string{
			"Sent faster than the account may send. Nothing is used up: waiting helps.",
			"The server did not say how long. Most of these limits are by the minute: send it again in one."}},
		{"a time to come", &codexapi.APIError{StatusCode: 503, Code: "server_is_overloaded", RetryAt: noon.Add(90 * time.Second)}, []string{
			"The model is overloaded, for everybody. None of your limits is used up: waiting helps.",
			"The server said: not before 12:01:30, in 1 minute."}},
		{"a time that has come", &codexapi.APIError{StatusCode: 429, Code: "slow_down", RetryAt: noon.Add(-time.Second)}, []string{
			"The requests came faster and faster. Nothing is used up: waiting helps.",
			"The time the server gave is up: send it again."}},
		{"larger than the limit", &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", RetryAt: noon.Add(time.Minute),
			Message: "Request too large on tokens per min (TPM): Limit 30000, Requested 45000."}, []string{
			"This one request is larger than the whole limit: 45,000, of 30,000. Waiting does not help.",
			"Send less: a new session, a shorter file. Or ask for a higher limit: https://platform.openai.com/settings/organization/limits"}},
		{"no balance", &codexapi.APIError{StatusCode: 429, Type: "insufficient_quota", Code: "credit_balance_exhausted"}, []string{
			"The balance this request is paid from is used up. Waiting does not help.",
			"Whoever pays for the organization can add credits; they take a few minutes to count: https://platform.openai.com/settings/organization/billing/overview"}},
		{"inside a stream", fmt.Errorf("request 3: %w", &codexapi.StreamError{Event: "response.failed", Code: "credit_balance_exhausted"}), []string{
			"The balance this request is paid from is used up. Waiting does not help.",
			"Whoever pays for the organization can add credits; they take a few minutes to count: https://platform.openai.com/settings/organization/billing/overview"}},
		{"a code of tomorrow, a type of today", &codexapi.APIError{StatusCode: 429, Type: "insufficient_quota", Code: "wallet_empty"}, []string{
			"The balance is used up, or a spending limit is reached: this error does not say which. Waiting does not help.",
			"See the balance on https://platform.openai.com/settings/organization/billing/overview and the limits: https://platform.openai.com/settings/organization/limits"}},
		{"a plan", &codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", ResetsAt: reset.Unix(), WindowMinutes: 300}, []string{
			"The plan's 5h limit is used up. It starts over at 13:10, in 1h10m.",
			"Credits, or a larger plan, go on at once: https://chatgpt.com/codex/settings/usage"}},
		{"a plan, long over", &codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", ResetsAt: noon.Add(-time.Hour).Unix()}, []string{
			"What the plan has for Codex is used up.",
			"Credits, or a larger plan, go on at once: https://chatgpt.com/codex/settings/usage"}},
		{"some models' own limit", &codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", LimitName: "Other\x1b models", ResetsAt: reset.Unix(), WindowMinutes: 300}, []string{
			"The plan's 5h limit for Other models is used up. It starts over at 13:10, in 1h10m.",
			"Another model may go on now."}},
		{"a workspace", &codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", Reached: "workspace_member_credits_depleted", ResetsAt: reset.Unix()}, []string{
			"The workspace is out of credits. Waiting does not help.",
			"Ask its owner to add some."}},
		{"402 and no code", &codexapi.APIError{StatusCode: 402, Message: "Insufficient Balance"}, []string{
			"The provider wants to be paid first. Waiting does not help.",
			"Whoever pays can see the balance: https://platform.openai.com/settings/organization/billing/overview"}},
		{"429 and a kind nobody knows", &codexapi.APIError{StatusCode: 429, Code: "too_many_moons", Message: "Too many moons."}, nil},
		{"not a limit", &codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded"}, nil},
		{"no reply at all", errors.New("connection reset"), nil},
	} {
		if got := explain(c.err, openAI, 0, noon); !slices.Equal(got, c.want) {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

// TestExplainElsewhere: another provider uses OpenAI's codes, but its accounts
// are not on OpenAI's pages; and the server's clock is not this one's.
func TestExplainElsewhere(t *testing.T) {
	for kind := range reasons {
		got := explain(&codexapi.APIError{StatusCode: 429, Code: kind}, Place{Name: "Router"}, 0, noon)
		if s := strings.Join(got, "\n"); len(got) != 2 || strings.Contains(s, "https://") {
			t.Errorf("%s: %q", kind, got)
		}
	}
	k := NewKeeper()
	k.skew = -2 * time.Hour // this computer's clock is two hours slow
	got := k.Explain(&codexapi.APIError{StatusCode: 429, Type: "usage_limit_reached", ResetsAt: noon.Add(3 * time.Hour).Unix()}, openAI, noon)
	if want := "What the plan has for Codex is used up. It starts over at 13:00, in 1h."; got[0] != want {
		t.Errorf("%q, want %q", got[0], want)
	}
	got = explain(&codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Limit 30000, Requested 45000."}, Place{Name: "Router"}, 0, noon)
	if want := "Send less: a new session, a shorter file. Or ask Router for a higher limit."; len(got) != 2 || got[1] != want {
		t.Errorf("larger than the limit of another: %q, want %q", got, want)
	}
}
