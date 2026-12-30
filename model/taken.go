package model

import (
	"errors"
	"net/http"
	"slices"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/httpclient"
)

// NotTaken reports whether err, of a request that got no reply, says that
// the server did not take it up: it never got there, or the API answered
// with an error in place of a reply. Then nothing was written, and there is
// nothing to bill.
//
// Of any other error, a connection that broke, a time that ran out, nobody on
// this side can say what the server did. Nor of a 408, a 502 or a 504: that
// is the word of a server on the way, which has lost sight of the one that
// answers. Lesson 69 asks this of a picture before it sends for it again;
// Lesson 89, of every request, for the account.
func NotTaken(err error) bool {
	var un *Unsupported
	var large *codexapi.MessageTooLargeError
	if codexapi.NeverSent(err) || httpclient.Untrusted(err) || errors.As(err, &un) || errors.As(err, &large) {
		return true
	}
	var ae *codexapi.APIError
	return errors.As(err, &ae) && !slices.Contains([]int{http.StatusRequestTimeout, http.StatusBadGateway, http.StatusGatewayTimeout}, ae.StatusCode)
}
