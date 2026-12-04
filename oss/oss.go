// Package oss gets a model server on this machine ready before a session
// sends it anything: Ollama or LM Studio, the two that kcodex exec -oss
// knows. Is it running? Is it new enough to speak the Responses API? Has
// it the model, and if not, can it get it? A request sent without asking
// fails too, but later, and with an error that does not say what to do:
// connection refused, 404 page not found, model not found. Lesson 28.
//
// Codex has a crate for each server (ollama, lmstudio) and one that picks
// between them (utils/oss); kcodex has this package. The servers are
// faked in tests by package osstest, word for word.
package oss

import (
	"net"
	"net/http"
	"time"

	"github.com/programming-pupil/kernel-codex/provider"
)

// The model -oss asks for when -m does not say: Codex's, OpenAI's open
// model, under the name each server knows it by.
const (
	DefaultOllamaModel   = "gpt-oss:20b"
	DefaultLMStudioModel = "openai/gpt-oss-20b"
)

// Providers are the ids -local-provider and oss_provider take: the
// built-in providers that are servers on this machine.
var Providers = []string{provider.LMStudio, provider.Ollama}

// DefaultModel is the model -oss asks the provider id for when -m does
// not say; "" for an id that is not one of Providers.
func DefaultModel(id string) string {
	switch id {
	case provider.Ollama:
		return DefaultOllamaModel
	case provider.LMStudio:
		return DefaultLMStudioModel
	}
	return ""
}

// ConnectTimeout is how long a connection to the server may take: it is
// on this machine, or close by. Codex's (OLLAMA_CONNECTION_TIMEOUT).
const ConnectTimeout = 5 * time.Second

// newHTTPClient is the client a server's checks go out on when the caller
// gives none: ConnectTimeout to connect, and no limit after that, for a
// pull may take an hour. The context ends it.
func newHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: ConnectTimeout}).DialContext
	return &http.Client{Transport: t}
}
