package model

import (
	"context"
	"errors"
	"net/http"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// Elsewhere says whether the request that failed with err, sent again as Classify says and
// given up by then, may go through on another model of the same server: the model is not
// there any more, this key may not use it, it is busy, it takes no such request. Lesson 98.
//
// Not, if another model does not change what is wrong. The user stopped it. A safety check
// did: what one model may not be told is not to be tried on the next. The money is used up.
// The key is wrong. Nobody can be reached.
//
// Codex has a list of the errors that stop a turn for good (is_terminal_sampling_outcome,
// core/src/responses_retry.rs), and tries the other model after any else.
func Elsewhere(err error) bool {
	if errors.Is(err, context.Canceled) || ContentFiltered(err) || Classify(err).Retry == Offline {
		return false
	}
	var ae *codexapi.APIError
	var se *codexapi.StreamError
	switch {
	case errors.As(err, &ae):
		return ae.StatusCode != http.StatusUnauthorized && !everywhere[ae.Code] && !everywhere[ae.Type]
	case errors.As(err, &se):
		return !everywhere[se.Code]
	}
	return true
}

// everywhere are the errors that every model of a server would answer with.
var everywhere = map[string]bool{
	"cyber_policy":                  true,
	"bio_policy":                    true,
	"content_policy_violation":      true,
	"misalignment_policy_violation": true,
	"inference_hook_denied":         true,
	"invalid_prompt":                true, // OpenAI's word for a prompt its checks flagged

	"insufficient_quota":                true,
	"credit_balance_exhausted":          true,
	"billing_not_active":                true,
	"organization_usage_limit_exceeded": true,
	"api_key_spend_limit_exceeded":      true,
	"project_spend_limit_exceeded":      true,
	"organization_spend_limit_exceeded": true,
}

// Otherwise says whether, of the same model, something else may be asked with a hope of an
// answer, once the request that failed with err was given up: it was this request that did
// not go through, and not any. Lesson 102: the server is asked to make a conversation short,
// and if it does not, the model for a summary, with a request of the same length.
//
// So not after all that Elsewhere says no to, and not if the model is gone, or this key may
// not use it, or it is busy, or a limit is reached: the next request would hear the same.
func Otherwise(err error) bool {
	if !Elsewhere(err) {
		return false
	}
	if _, long := AsTooLong(err); long {
		return true // a shorter one may
	}
	var ae *codexapi.APIError
	var se *codexapi.StreamError
	switch {
	case errors.As(err, &ae):
		s := ae.StatusCode
		return s != http.StatusTooManyRequests && s != http.StatusForbidden && s != http.StatusPaymentRequired &&
			!overloaded(ae.Code) && !fatalCodes[ae.Code] && !fatalCodes[ae.Type]
	case errors.As(err, &se):
		return se.Code != "rate_limit_exceeded" && !overloaded(se.Code) && !fatalCodes[se.Code]
	}
	return true
}
