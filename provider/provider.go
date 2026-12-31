// Package provider says where the requests of a session go, and how: the
// address of a Responses API server, its key, the headers and the query
// parameters it wants, how often to try again and how long to wait. A
// provider is one such server: OpenAI's, Azure's, an Ollama on this
// machine, a company's gateway. Lesson 26.
//
// The config names them in a table, [model_providers.<id>], and picks one,
// model_provider = "<id>". A few are built in (BuiltIn); the config may
// add others, under ids of their own (Merge). Codex's is the same table,
// ModelProviderInfo (model-provider-info/src/lib.rs), with more fields: a
// few come with the lessons on what they serve; the gateway's OAuth and
// the clouds' credentials (aws, project_id, location, credential_file)
// kcodex has not.
package provider

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/dialect"
	"github.com/programming-pupil/kernel-codex/spend"
	"github.com/programming-pupil/kernel-codex/websearch"
)

// The ids of the providers built into kcodex.
const (
	OpenAI   = "openai"
	Ollama   = "ollama"
	LMStudio = "lmstudio"
)

// reserved are the ids a provider of the config may not take: kcodex's
// built-in ones, and the built-in ones of Codex kcodex has not (Amazon
// Bedrock, Google Cloud's Vertex AI: the next lesson). Codex reserves the
// same six (config/src/config_toml.rs, RESERVED_MODEL_PROVIDER_IDS).
var reserved = []string{OpenAI, Ollama, LMStudio, "amazon-bedrock", "amazon-bedrock-runtime", "gcp"}

// Retries and waits, Codex's (model-provider-info/src/lib.rs).
const (
	// DefaultStreamMaxRetries is how many times a request goes out again
	// when the provider does not say: stream_max_retries.
	DefaultStreamMaxRetries = 5
	// MaxStreamMaxRetries is as many as a provider may ask for: more is
	// cut down to it.
	MaxStreamMaxRetries = 100
	// DefaultIdleTimeout is how long a reply may go without an event when
	// the provider does not say: stream_idle_timeout_ms.
	DefaultIdleTimeout = codexapi.DefaultIdleTimeout
	// DefaultConnectTimeout is how long a WebSocket's handshake may take
	// when the provider does not say: websocket_connect_timeout_ms.
	// Lesson 32.
	DefaultConnectTimeout = codexapi.DefaultConnectTimeout
)

// OpenAIKeyVar is the variable the key of a provider that requires
// OpenAI's is read from: kcodex has no login yet (a later lesson).
const OpenAIKeyVar = "OPENAI_API_KEY"

// Info is one provider: a [model_providers.<id>] table. Only Name and
// BaseURL are needed; any other field left zero is the default.
type Info struct {
	// Name is what it is called; not empty.
	Name string `toml:"name"`
	// BaseURL is the address of its Responses API, up to the part before
	// /responses: "https://api.openai.com/v1".
	BaseURL string `toml:"base_url"`
	// EnvKey is the variable its key is in, sent as "Authorization:
	// Bearer <key>". Codex's first choice for a key: the next lesson says
	// why, and what else there is.
	EnvKey string `toml:"env_key"`
	// EnvKeyInstructions, if set, says how to get a key into EnvKey's
	// variable: the error for a variable not set ends with it. Lesson 27.
	EnvKeyInstructions string `toml:"env_key_instructions"`
	// ExperimentalBearerToken is a key written in the config itself, sent
	// as EnvKey's would be. For a program that writes a config of its
	// own: a config.toml gets copied, shared and shown, and its key with
	// it. EnvKey, if set, comes first, and a variable not set is an error
	// still. Codex's name, and its advice (model-provider-info). Lesson 27.
	ExperimentalBearerToken string `toml:"experimental_bearer_token"`
	// Auth, if set, is a command that prints the token to send: a token
	// that runs out, that a credential helper fetches. It takes the place
	// of a key: none of EnvKey, ExperimentalBearerToken and
	// RequiresOpenAIAuth may be set with it. Lesson 27.
	Auth *CommandAuth `toml:"auth"`
	// RequiresOpenAIAuth says it takes OpenAI's key, the one kcodex logs in
	// with: $OPENAI_API_KEY. The built-in openai does. EnvKey, if set,
	// comes first.
	RequiresOpenAIAuth bool `toml:"requires_openai_auth"`
	// WireAPI is the protocol it speaks: "responses", the Responses API;
	// or "chat", Chat Completions, for a server that speaks nothing else
	// (Lesson 31). "": responses.
	WireAPI string `toml:"wire_api"`
	// QueryParams are added to the address of every request: Azure's
	// api-version.
	QueryParams map[string]string `toml:"query_params"`
	// HTTPHeaders are sent with every request, name to value.
	HTTPHeaders map[string]string `toml:"http_headers"`
	// EnvHTTPHeaders are sent with every request, name to the variable
	// that holds the value. A variable not set, or blank, sends nothing.
	EnvHTTPHeaders map[string]string `toml:"env_http_headers"`
	// StreamMaxRetries is how many times a request that failed for a
	// reason that may pass goes out again. nil: DefaultStreamMaxRetries.
	// At most MaxStreamMaxRetries.
	StreamMaxRetries *int `toml:"stream_max_retries"`
	// StreamIdleTimeoutMS is how long a reply may go without an event, in
	// milliseconds, before it counts as stuck. nil: DefaultIdleTimeout.
	StreamIdleTimeoutMS *int64 `toml:"stream_idle_timeout_ms"`
	// SupportsWebsockets says it serves the Responses API over a
	// WebSocket too, at the address of POST /responses: a session keeps
	// one connection open, and a request that only adds to the last one
	// carries only what is new (Lesson 32). The built-in openai does, at
	// OpenAI's own address. Not with wire_api = "chat".
	SupportsWebsockets bool `toml:"supports_websockets"`
	// SupportsStandaloneWebSearch says it has a service to search the web
	// with a request of its own, POST /alpha/search next to /responses:
	// what a model asked over Responses Lite searches with (web.run). The
	// built-in openai has, at OpenAI's own address. Without it such a
	// model is asked the plain way when it may search, for the server's
	// own web_search. Not with wire_api = "chat". Lesson 64.
	SupportsStandaloneWebSearch bool `toml:"supports_standalone_web_search"`
	// SupportsImageGeneration says it has the Images API, POST
	// /images/generations and /images/edits next to /responses, for the
	// tool image_gen.imagegen; each picture is paid with this provider's
	// key. The built-in openai has, at OpenAI's own address. Not with
	// wire_api = "chat", where a tool's result has no pictures. (Codex goes
	// by how the user has signed in: with an API key there is no such tool
	// at all.) Lesson 69.
	SupportsImageGeneration bool `toml:"supports_image_generation"`
	// WebsocketConnectTimeoutMS is how long a WebSocket's handshake may
	// take, in milliseconds. nil: DefaultConnectTimeout.
	WebsocketConnectTimeoutMS *int64 `toml:"websocket_connect_timeout_ms"`
	// ModelCatalogURL, if set, is where the provider's model catalog is,
	// the whole address: GET it, with the query parameters, the headers
	// and the key of its requests, and client_version added, and a catalog
	// in Codex's form comes back, {"models": [...]}. That catalog is then
	// all the models there are (models.Source.Only). Without it, kcodex
	// asks no server for a catalog. Lesson 34.
	ModelCatalogURL string `toml:"model_catalog_url"`
	// ModelPrices are what its models cost, by name:
	// [model_providers.<id>.model_prices."<model>"]. OpenAI's own prices
	// kcodex knows; of any other provider's models it says that there is no
	// price, unless there is one here. Lesson 89.
	ModelPrices map[string]Price `toml:"model_prices"`
	// Capabilities says what the provider takes of the API's optional
	// parts, where kcodex cannot tell by itself. Lesson 37.
	Capabilities Capabilities `toml:"capabilities"`
}

// Price is what a model costs at a provider, in dollars for a million tokens.
type Price struct {
	Input  float64 `toml:"input"`
	Output float64 `toml:"output"`
	// CachedInput is for input read from a cache; CacheWrite, for input kept
	// in one. Not set: what other input costs.
	CachedInput *float64 `toml:"cached_input"`
	CacheWrite  *float64 `toml:"cache_write"`
}

// Rates is p for package spend.
func (p Price) Rates() (spend.Rates, error) {
	return spend.PerMillion(p.Input, p.Output, p.CachedInput, p.CacheWrite)
}

// Prices are those of all: each provider's ModelPrices.
func Prices(all map[string]Info) spend.Prices {
	prices := spend.Prices{}
	for id, p := range all {
		for model, price := range p.ModelPrices {
			r, err := price.Rates()
			if err != nil {
				continue // Check has said so
			}
			if prices[id] == nil {
				prices[id] = map[string]spend.Rates{}
			}
			prices[id][model] = r
		}
	}
	return prices
}

// Capabilities are a provider's say on the API's optional parts. A field
// not set leaves the default. Codex's ModelProviderCapabilities
// (model-provider-info/src/capabilities.rs) has the same, but for
// web_search, which is kcodex's own.
type Capabilities struct {
	// CyberAccessPrograms says whether a request may carry
	// access_programs.cyber (Lesson 37). Not set: the built-in openai
	// does, no other provider does. It says only that the field may go:
	// whether the account may use a program is the server's to decide.
	CyberAccessPrograms *bool `toml:"cyber_access_programs"`
	// WebSearch says whether the server has a web_search tool that it
	// runs. Not set: one that speaks the Responses API does. A server
	// that does not refuses the tool, and every request after a search
	// too, for the history has it: Codex issue 24612. Lesson 63.
	WebSearch *bool `toml:"web_search"`
	// ExternalWebAccess says whether that tool may fetch pages, or only
	// search what the server has kept: "live" and "indexed" are then not
	// to be had. Not set: it may. Lesson 63.
	ExternalWebAccess *bool `toml:"external_web_access"`
	// RemoteCompaction says whether the server makes a conversation short
	// itself: "v2", asked with a compaction_trigger in a request like any
	// other, or "unsupported". (v1 was an address of its own, which Codex
	// does not use any more.) Not set: Compacts. Lesson 102.
	RemoteCompaction string `toml:"remote_compaction" enum:"v2,unsupported"`
	// CannotRead is what of a conversation that began elsewhere the server does not read, by
	// dialect.Named's names: it is written another way for it. Not set: NotRead's defaults. An
	// empty list: the server reads all there is, or says so if it does not. kcodex's own.
	// Lesson 108.
	CannotRead []string `toml:"cannot_read" enum:"namespaces,custom_tools,web_searches,tool_searches,effort_updates,tool_lists,lone_outputs,second_outputs,plain_thoughts,developer_role,long_call_ids,call_ids_over_9,results_apart"`
}

// SupportsCyberAccessPrograms reports whether a request to the provider
// may carry access_programs.cyber: what its capabilities say, or, not
// said, whether id is openai. It goes by the id the config gives the
// provider, never by its name: anyone may name a provider "OpenAI". So
// does Codex (supports_cyber_access_programs,
// model-provider-info/src/lib.rs).
func (i Info) SupportsCyberAccessPrograms(id string) bool {
	if c := i.Capabilities.CyberAccessPrograms; c != nil {
		return *c
	}
	return id == OpenAI
}

// Compacts reports whether the provider makes a conversation short itself: what its
// capabilities say, or, not said, whether it is OpenAI, by its id, or Azure. The last goes
// by the name or the address, for it has no id of its own: so does Codex
// (is_azure_responses_provider, codex-api/src/provider.rs). Most servers that speak the
// Responses API have nothing of the kind. Lesson 102.
func (i Info) Compacts(id string) bool {
	switch {
	case i.Chat(): // whatever is said: Chat Completions has no such item
		return false
	case i.Capabilities.RemoteCompaction != "":
		return i.Capabilities.RemoteCompaction == "v2"
	}
	return i.openAIs(id)
}

// openAIs reports whether the server is OpenAI's own, by the id, or Azure's.
func (i Info) openAIs(id string) bool {
	return id == OpenAI || strings.EqualFold(i.Name, "azure") || slices.ContainsFunc(azureHosts, func(s string) bool {
		return strings.Contains(strings.ToLower(i.BaseURL), s)
	})
}

// NotRead is what the provider's server does not read of a conversation, as far as anybody has
// said: its capabilities, or, those silent, what is known of the servers known by name. For
// Chat Completions that is on top of what the API has no place for. Of any other server nothing
// is known, and nothing is guessed: it gets the conversation as it is, and says if there is
// something it does not know (dialect.Complaint). One that drops it, and says nothing, only the
// user can know of: hence cannot_read. Lesson 108.
func (i Info) NotRead(id string) dialect.Set {
	if c := i.Capabilities.CannotRead; c != nil {
		not, _ := dialect.Named(c) // the config was checked
		return not
	}
	switch {
	case i.openAIs(id):
		// Asked on 2027-01-01, both APIs refused a call_id of 75 characters, and Responses a
		// reasoning item with its text in the open, which is how another server's comes.
		return dialect.PlainThoughts | dialect.LongCallIDs
	case id == Ollama && !i.Chat():
		// From its source (openai/responses.go, 41fe6e0, 2026-12). It answers 400 to the
		// types it does not know; a search it takes, and drops; and a model's template that
		// knows no developer drops what one says (template/template.go).
		return dialect.WebSearches | dialect.Efforts | dialect.ToolLists | dialect.DeveloperRole
	}
	return 0
}

// azureHosts are what the addresses of Azure's servers have in them.
var azureHosts = []string{"openai.azure.", "cognitiveservices.azure.", "aoai.azure.", "azure-api.", "azurefd.", "windows.net/openai"}

// SearchModes are the modes of allowed the provider's web search can do,
// Disabled among them always: all of them, but for Live and Indexed where
// no page may be fetched, and none where there is no search. Lesson 63.
func (i Info) SearchModes(allowed []websearch.Mode) []websearch.Mode {
	can := func(set *bool, otherwise bool) bool {
		if set != nil {
			return *set
		}
		return otherwise
	}
	modes := []websearch.Mode{websearch.Disabled}
	if i.Chat() || !can(i.Capabilities.WebSearch, true) { // Chat Completions has no such tool
		return modes
	}
	for _, m := range allowed {
		if m == websearch.Cached || m != websearch.Disabled && can(i.Capabilities.ExternalWebAccess, true) {
			modes = append(modes, m)
		}
	}
	return modes
}

// BuiltIn is the providers kcodex has without a config. openai sends its
// requests to openaiBaseURL, the config's openai_base_url, or "" for
// codexapi.DefaultBaseURL; the variables OPENAI_ORGANIZATION and
// OPENAI_PROJECT, if set, go along as headers, as in Codex
// (create_openai_provider). ollama and lmstudio are servers on this
// machine, at their default ports: they take no key, and get none. They
// get no web search either: who runs a model on this machine does not
// expect what it is asked to go out as a search (Lesson 63).
//
// openai speaks WebSocket at OpenAI's own address only (Lesson 32).
// Codex's does at any openai_base_url; but there is often a gateway
// there, or a relay, that has none, and a session would find out at its
// first request. A provider of the config says it with
// supports_websockets. The same goes for the standalone web search
// (Lesson 64), and supports_standalone_web_search; and for the Images API
// (Lesson 69), and supports_image_generation.
func BuiltIn(openaiBaseURL string) map[string]Info {
	no := false
	local := Capabilities{WebSearch: &no}
	return map[string]Info{
		OpenAI: {
			Name:               "OpenAI",
			BaseURL:            openaiBaseURL,
			RequiresOpenAIAuth: true,
			SupportsWebsockets: openaiBaseURL == "",

			SupportsStandaloneWebSearch: openaiBaseURL == "",
			SupportsImageGeneration:     openaiBaseURL == "",
			EnvHTTPHeaders: map[string]string{
				"OpenAI-Organization": "OPENAI_ORGANIZATION",
				"OpenAI-Project":      "OPENAI_PROJECT",
			},
		},
		Ollama:   {Name: "gpt-oss", BaseURL: "http://localhost:11434/v1", Capabilities: local},
		LMStudio: {Name: "gpt-oss", BaseURL: "http://localhost:1234/v1", Capabilities: local},
	}
}

// Merge is the providers there are: those built in, and those of the
// config, under their ids. A provider of the config may not take a
// reserved id: the error names each one that does. To send openai's
// requests elsewhere, there is openai_base_url. Each provider of the
// config is checked (Check); the error says which.
func Merge(builtIn, configured map[string]Info) (map[string]Info, error) {
	var taken []string
	for _, id := range slices.Sorted(maps.Keys(configured)) {
		if slices.Contains(reserved, id) {
			taken = append(taken, "`"+id+"`")
		}
	}
	if taken != nil {
		return nil, fmt.Errorf("model_providers contains reserved built-in provider IDs: %s. "+
			"Built-in providers cannot be overridden. Rename your custom provider (for example, `openai-custom`)",
			strings.Join(taken, ", "))
	}
	all := maps.Clone(builtIn)
	for _, id := range slices.Sorted(maps.Keys(configured)) {
		p := configured[id]
		if err := p.Check(); err != nil {
			return nil, fmt.Errorf("model_providers.%s: %w", id, err)
		}
		all[id] = p
	}
	return all, nil
}

// Select is the provider id names, among all. "" is openai.
func Select(id string, all map[string]Info) (Info, error) {
	if id == "" {
		id = OpenAI
	}
	p, ok := all[id]
	if !ok {
		return Info{}, fmt.Errorf("model provider `%s` not found", id)
	}
	return p, nil
}

// Check says what is wrong with p, if anything: an empty name, a protocol
// kcodex does not speak, a negative count, a wait of no time. Chat
// Completions it speaks, where Codex now refuses it (Lesson 31).
func (p Info) Check() error {
	for _, model := range slices.Sorted(maps.Keys(p.ModelPrices)) { // Lesson 89
		if _, err := p.ModelPrices[model].Rates(); err != nil {
			return fmt.Errorf("model_prices.%q: %w", model, err)
		}
	}
	switch {
	case strings.TrimSpace(p.Name) == "":
		return errors.New("provider name must not be empty")
	case p.WireAPI != "" && p.WireAPI != "responses" && !p.Chat():
		return fmt.Errorf(`wire_api = %q: want "responses" or "chat"`, p.WireAPI)
	case p.Chat() && p.Capabilities.RemoteCompaction == "v2": // Lesson 102
		return errors.New(`wire_api = "chat" cannot be combined with capabilities.remote_compaction = "v2"`)
	case p.StreamMaxRetries != nil && *p.StreamMaxRetries < 0:
		return fmt.Errorf("stream_max_retries = %d: it must not be negative", *p.StreamMaxRetries)
	case p.StreamIdleTimeoutMS != nil && *p.StreamIdleTimeoutMS <= 0:
		return fmt.Errorf("stream_idle_timeout_ms = %d: it must be more than 0", *p.StreamIdleTimeoutMS)
	case p.WebsocketConnectTimeoutMS != nil && *p.WebsocketConnectTimeoutMS <= 0:
		return fmt.Errorf("websocket_connect_timeout_ms = %d: it must be more than 0", *p.WebsocketConnectTimeoutMS)
	case p.Chat() && p.SupportsWebsockets:
		// Chat Completions has no WebSocket: the setting would do nothing.
		return errors.New(`wire_api = "chat" cannot be combined with supports_websockets`)
	case p.Chat() && p.SupportsStandaloneWebSearch:
		return errors.New(`wire_api = "chat" cannot be combined with supports_standalone_web_search`)
	case p.Chat() && p.SupportsImageGeneration:
		return errors.New(`wire_api = "chat" cannot be combined with supports_image_generation`)
	case p.ModelCatalogURL != "" && !absolute(p.ModelCatalogURL):
		// Codex finds out when it fetches, in the same words
		// (catalog_request_url); kcodex when it reads the config.
		return errors.New("model_catalog_url must be an absolute URL")
	}
	return p.checkAuth()
}

// checkAuth says what is wrong with p's Auth: a command left empty, or a
// key set as well. With two, which one goes out is a guess: Codex refuses
// the same pairs, in the same words (ModelProviderInfo::validate).
// Lesson 27.
func (p Info) checkAuth() error {
	a := p.Auth
	if a == nil {
		return nil
	}
	if strings.TrimSpace(a.Command) == "" {
		return errors.New("provider auth.command must not be empty")
	}
	var conflicts []string
	if p.EnvKey != "" {
		conflicts = append(conflicts, "env_key")
	}
	if p.ExperimentalBearerToken != "" {
		conflicts = append(conflicts, "experimental_bearer_token")
	}
	if p.RequiresOpenAIAuth {
		conflicts = append(conflicts, "requires_openai_auth")
	}
	switch {
	case conflicts != nil:
		return fmt.Errorf("provider auth cannot be combined with %s", strings.Join(conflicts, ", "))
	case a.TimeoutMS != nil && *a.TimeoutMS <= 0:
		return fmt.Errorf("auth.timeout_ms = %d: it must be more than 0", *a.TimeoutMS)
	case a.RefreshIntervalMS != nil && *a.RefreshIntervalMS < 0:
		return fmt.Errorf("auth.refresh_interval_ms = %d: it must not be negative; 0 fetches a new token only after a 401", *a.RefreshIntervalMS)
	}
	return nil
}

// StreamRetries is how many times a request that failed for a reason that
// may pass goes out again: stream_max_retries, cut down to
// MaxStreamMaxRetries, or DefaultStreamMaxRetries.
func (p Info) StreamRetries() int {
	if p.StreamMaxRetries == nil {
		return DefaultStreamMaxRetries
	}
	return min(*p.StreamMaxRetries, MaxStreamMaxRetries)
}

// ConnectTimeout is how long a WebSocket's handshake may take:
// websocket_connect_timeout_ms, or DefaultConnectTimeout. Lesson 32.
func (p Info) ConnectTimeout() time.Duration {
	if p.WebsocketConnectTimeoutMS == nil {
		return DefaultConnectTimeout
	}
	return time.Duration(*p.WebsocketConnectTimeoutMS) * time.Millisecond
}

// IdleTimeout is how long a reply may go without an event:
// stream_idle_timeout_ms, or DefaultIdleTimeout.
func (p Info) IdleTimeout() time.Duration {
	if p.StreamIdleTimeoutMS == nil {
		return DefaultIdleTimeout
	}
	return time.Duration(*p.StreamIdleTimeoutMS) * time.Millisecond
}
