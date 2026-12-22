package provider

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// LookupEnv reads a variable of the environment: os.LookupEnv, or a
// test's. The package reads none itself: the program passes it.
type LookupEnv func(name string) (string, bool)

// KeySource says where the key of p comes from: the variable it is read
// from, or "" for none. EnvKey comes first, then a key in the config
// (ExperimentalBearerToken: no variable), then OpenAI's key. Codex goes
// the same way (model-provider/src/auth.rs, resolve_provider_auth): a key
// in a variable, a key in the config, else the login if the provider
// requires OpenAI's, else nothing at all.
func (p Info) KeySource() string {
	switch {
	case p.EnvKey != "":
		return p.EnvKey
	case p.ExperimentalBearerToken != "":
		return ""
	case p.RequiresOpenAIAuth:
		return OpenAIKeyVar
	}
	return ""
}

// Key is p's key, read from its variable (KeySource), or the one in the
// config (ExperimentalBearerToken); "" if it takes none. A variable not
// set, or blank, is an error: the request would go out without the key,
// and come back 401. Codex says the same (EnvVarError), and what
// env_key_instructions say after it (Lesson 27). It does not fall back on
// the key in the config: the user asked for the variable's.
func (p Info) Key(env LookupEnv) (string, error) {
	name := p.KeySource()
	if name == "" {
		return p.ExperimentalBearerToken, nil
	}
	if v, _ := env(name); strings.TrimSpace(v) != "" {
		return v, nil
	}
	if name == OpenAIKeyVar && p.EnvKey == "" {
		return "", errors.New("OPENAI_API_KEY is not set")
	}
	if p.EnvKeyInstructions != "" {
		return "", fmt.Errorf("missing environment variable: `%s`. %s", name, p.EnvKeyInstructions)
	}
	return "", fmt.Errorf("missing environment variable: `%s`", name)
}

// Header is what p sends with every request: HTTPHeaders, then
// EnvHTTPHeaders whose variable is set and not blank. A name that is not
// a header's, or a value that cannot be one, is left out, as in Codex
// (build_header_map).
func (p Info) Header(env LookupEnv) http.Header {
	h := http.Header{}
	for name, value := range p.HTTPHeaders {
		if validHeader(name, value) {
			h.Set(name, value)
		}
	}
	for name, variable := range p.EnvHTTPHeaders {
		if v, _ := env(variable); strings.TrimSpace(v) != "" && validHeader(name, v) {
			h.Set(name, v)
		}
	}
	return h
}

// validHeader reports whether name and value make a header.
func validHeader(name, value string) bool {
	if name == "" || strings.ContainsFunc(name, func(r rune) bool {
		return r <= ' ' || r >= 0x7f || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, r)
	}) {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool { return r == '\r' || r == '\n' || r == 0 })
}

// Query is what p adds to the address of every request.
func (p Info) Query() url.Values {
	q := url.Values{}
	for k, v := range p.QueryParams {
		q.Set(k, v)
	}
	return q
}

// URL is where p's requests go: the base URL (codexapi.DefaultBaseURL if
// p has none), /responses or, for Chat Completions, /chat/completions
// (Lesson 31), the query parameters. Each value of these is written
// <redacted>: a gateway may put a key there.
func (p Info) URL() string {
	base := p.BaseURL
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	path := "/responses"
	if p.Chat() {
		path = "/chat/completions"
	}
	u := strings.TrimRight(base, "/") + path
	var q []string
	for _, k := range slices.Sorted(maps.Keys(p.QueryParams)) {
		q = append(q, url.QueryEscape(k)+"=<redacted>")
	}
	if q != nil {
		u += "?" + strings.Join(q, "&")
	}
	return u
}

// Client is a client that sends requests to p: its address, its query
// parameters, its headers, its key, its idle timeout. With an auth
// command, the token of each request is the command's (CommandToken),
// and the command first runs when the first request goes (Lesson 27).
// The error says what is missing: a key.
func (p Info) Client(env LookupEnv) (*codexapi.Client, error) {
	key, err := p.Key(env)
	if err != nil {
		return nil, err
	}
	base := p.BaseURL
	if base == "" {
		base = codexapi.DefaultBaseURL
	}
	c := &codexapi.Client{BaseURL: base, APIKey: key, Query: p.Query(), Header: p.Header(env),
		IdleTimeout: p.IdleTimeout(), ConnectTimeout: p.ConnectTimeout()}
	if p.Auth != nil {
		c.Auth = NewCommandToken(*p.Auth)
	}
	return c, nil
}

// Chat reports whether p speaks Chat Completions (wire_api = "chat"):
// its model is model.Chat, not the Responses API's. Lesson 31.
func (p Info) Chat() bool { return p.WireAPI == "chat" }
