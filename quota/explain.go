package quota

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/internal/lines"
)

// Place is who a request went to.
type Place struct {
	Name string // to call it by
	// OpenAI says that it is OpenAI's own address. Only then may a page of
	// OpenAI's be the place to look at: a key of another's has nothing there.
	OpenAI bool
}

// reason is why a request was refused, for somebody who wants to work on.
type reason struct {
	what  string // what ran out, and whether waiting helps: never left out
	who   string // who can do what about it, at OpenAI
	where string // and the page to do it on
}

const platform = "https://platform.openai.com/settings/"

// OpenAI's pages, for the account and for what no reply says.
const (
	BalancePage = platform + "organization/billing/overview"
	LimitsPage  = platform + "organization/limits"
	keysPage    = platform + "organization/api-keys"
	chatgptPage = "https://chatgpt.com/codex/settings/usage"
)

// reasons are by the error's code, or its type where it has none. All but the
// last eight are of an API key: "Handle a 429 after SDK retries" in OpenAI's
// rate limits guide, and its page of error codes. The last eight are of a
// ChatGPT account, after Codex (UsageLimitReachedError, protocol/src/error.rs).
//
// Codex has one sentence for the balance and OpenAI's own limit, "Quota
// exceeded. Check your plan and billing details.", one for each spending limit,
// "Your API key has reached its spend limit.", and "exceeded retry limit, last
// status: 429 Too Many Requests" for the rest.
var reasons = map[string]reason{
	"rate_limit_exceeded":  {"Sent faster than the account may send. Nothing is used up: waiting helps.", "", ""},
	"slow_down":            {"The requests came faster and faster. Nothing is used up: waiting helps.", "", ""},
	"server_is_overloaded": {"The model is overloaded, for everybody. None of your limits is used up: waiting helps.", "", ""},
	"flex_unavailable":     {"No room at the flex price just now. Nothing is used up: waiting helps, and so does another service_tier.", "", ""},

	"credit_balance_exhausted": {"The balance this request is paid from is used up. Waiting does not help.",
		"Whoever pays for the organization can add credits; they take a few minutes to count", BalancePage},
	"billing_not_active": {"Billing is not active for the organization that pays. Waiting does not help.",
		"Its owner can look at the billing settings", BalancePage},
	"api_key_spend_limit_exceeded": {"This API key has spent what it may in a month. Waiting does not help before the next one.",
		"Whoever has the key, or an administrator, can raise its limit", keysPage},
	"project_spend_limit_exceeded": {"The project has spent what it may in a month. Waiting does not help before the next one.",
		"Its limit can be raised in the project's settings, under Limits", platform},
	"organization_spend_limit_exceeded": {"The organization has spent what it may in a month. Waiting does not help before the next one.",
		"An owner can raise its limit", LimitsPage},
	"organization_usage_limit_exceeded": {"The organization has used what OpenAI lets it use in a month: OpenAI's limit, not one that you set. Waiting does not help before the next one.",
		"Ask OpenAI for a higher usage limit; raising a spending limit does not raise it", LimitsPage},
	"insufficient_quota": {"The balance is used up, or a spending limit is reached: this error does not say which. Waiting does not help.",
		"See the balance on " + BalancePage + " and the limits", LimitsPage},

	"usage_limit_reached": {"What the plan has for Codex is used up.",
		"Credits, or a larger plan, go on at once", chatgptPage},
	"usage_not_included": {"The plan does not have Codex in it. Waiting does not help.",
		"A plan that has it", "https://chatgpt.com/explore/plus"},
	"workspace_owner_credits_depleted": {"The workspace is out of credits. Waiting does not help.",
		"You own it: add credits", chatgptPage},
	"workspace_member_credits_depleted": {"The workspace is out of credits. Waiting does not help.",
		"Ask its owner to add some", ""},
	"workspace_owner_usage_limit_reached": {"You have spent what the workspace lets you. Waiting does not help before the next month.",
		"You own it: raise the limit", chatgptPage},
	"workspace_member_usage_limit_reached": {"You have spent what the workspace lets you. Waiting does not help before the next month.",
		"Ask its owner to raise the limit", ""},
}

// paid is for a provider that says no more than 402 Payment Required.
var paid = reason{"The provider wants to be paid first. Waiting does not help.", "Whoever pays can see the balance", BalancePage}

// Explain is what the user should know of err, a request's that failed, if a
// limit is why: what ran out and whether waiting helps, then who can do what
// about it. nil if it is not about a limit, or of a kind not known here: the
// server's own words are all there is to say then, and they are said already.
func (k *Keeper) Explain(err error, at Place, now time.Time) []string {
	k.mu.Lock()
	skew := k.skew
	k.mu.Unlock()
	return explain(err, at, skew, now)
}

func explain(err error, at Place, skew time.Duration, now time.Time) []string {
	var api codexapi.APIError
	var ae *codexapi.APIError
	var se *codexapi.StreamError
	switch {
	case errors.As(err, &ae):
		api = *ae
	case errors.As(err, &se): // it came after the 200 OK, and says the same things
		api = codexapi.APIError{Code: se.Code, Message: se.Message, RetryAt: se.RetryAt}
	default:
		return nil
	}
	r, ok := reasons[api.Code]
	if !ok {
		r, ok = reasons[api.Type]
	}
	if !ok && api.StatusCode == http.StatusPaymentRequired {
		r, ok = paid, true
	}
	if !ok {
		return nil
	}
	kind := cmp.Or(api.Code, api.Type)
	if kind == "usage_limit_reached" {
		if of, ok := reasons[api.Reached]; ok {
			r = of
		} else {
			w := Window{Minutes: api.WindowMinutes, Resets: time.Unix(api.ResetsAt, 0).Add(skew)}
			what := "What the plan has for Codex"
			if w.Minutes > 0 {
				what = "The plan's " + w.Label("")
			}
			if of := lines.Plain(api.LimitName, maxName); of != "" { // some models' own
				what = strings.TrimSuffix(what, " for Codex") + " for " + of
				r.who, r.where = "Another model may go on now", ""
			}
			r.what = what + " is used up."
			if w.Resets.After(now) && w.Resets.Before(now.Add(longest)) {
				r.what += fmt.Sprintf(" It starts over %s, in %s.", clockAt(w.Resets, now), howLong(w.Resets.Sub(now)))
			}
		}
	}
	if asked, limit, ok := codexapi.OverLimit(api.Message); ok && kind == "rate_limit_exceeded" {
		more := "for a higher limit: " + LimitsPage
		if !at.OpenAI {
			more = at.Name + " for a higher limit."
		}
		return []string{fmt.Sprintf("This one request is larger than the whole limit: %s, of %s. Waiting does not help.", grouped(asked), grouped(limit)),
			"Send less: a new session, a shorter file. Or ask " + more}
	}
	if r.who != "" {
		return []string{r.what, see(r, at)}
	}
	switch {
	case api.RetryAt.After(now):
		return []string{r.what, fmt.Sprintf("The server said: not before %s, in %s.", api.RetryAt.In(now.Location()).Format("15:04:05"), howLong(api.RetryAt.Sub(now)))}
	case !api.RetryAt.IsZero():
		return []string{r.what, "The time the server gave is up: send it again."}
	}
	return []string{r.what, "The server did not say how long. Most of these limits are by the minute: send it again in one."}
}

// see is what can be done, and where. What OpenAI's pages are for is only true
// of OpenAI.
func see(r reason, at Place) string {
	switch {
	case !at.OpenAI:
		return "See your account at " + at.Name + "."
	case r.where == "":
		return r.who + "."
	}
	return r.who + ": " + r.where
}
