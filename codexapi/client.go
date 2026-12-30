package codexapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is where requests go unless told otherwise. Like Codex
// (model-provider-info/src/lib.rs), the base URL runs up to and including
// /v1, and the client adds the path /responses.
const DefaultBaseURL = "https://api.openai.com/v1"

// ResponsesLiteHeader is the request header that asks for Responses Lite,
// set to "true". The name is Codex's (core/src/client.rs). Lesson 25.
const ResponsesLiteHeader = "x-openai-internal-codex-responses-lite"

// Client sends requests to one Responses API server.
type Client struct {
	BaseURL string // e.g. DefaultBaseURL
	// APIKey is sent as "Authorization: Bearer <key>"; never traced. ""
	// sends no Authorization: a server on this machine may want none
	// (Lesson 26).
	APIKey string
	// Auth, if set, gives each request its token in place of APIKey: a
	// token that runs out, that a command fetches, say. A 401 to it gets
	// one more try, with the token Auth.Refresh gives. Lesson 27.
	Auth Credentials
	// Query is added to the address of every request: Azure's
	// api-version, say. Lesson 26.
	Query url.Values
	// Header is sent with every request. The headers the client sets
	// itself (Content-Type, Accept, Authorization when there is a key,
	// Responses Lite's) win over these. Lesson 26.
	Header http.Header
	HTTP   *http.Client // nil means http.DefaultClient
	// Trace, if set, receives the request body and the raw reply, so you can
	// see exactly what goes over the wire.
	Trace io.Writer
	// IdleTimeout is how long Stream waits for the next event before it
	// gives up on the reply; 0 means DefaultIdleTimeout.
	IdleTimeout time.Duration
	// RequestID, if set, names each HTTP request the client sends, a new
	// name each time, a request sent again included, in
	// ClientRequestIDHeader. OpenAI logs it: a request that timed out, or
	// never got an answer, can be found by it. The API reference says to
	// make it unique per request; Codex sends the thread's id there
	// instead. Lesson 30.
	RequestID func() string
	// ConnectTimeout is how long a WebSocket's handshake may take
	// (Connect); 0 means DefaultConnectTimeout. Lesson 32.
	ConnectTimeout time.Duration
	// Heard, if set, is told of what the server says besides the answer
	// (Heard), of every reply there is: one that streams, one that is an
	// error, a WebSocket's handshake; and of the events that say it where a
	// reply has no headers. There is one place for each of the two that a
	// reply comes in by: send and dial. It is called before anyone sees the
	// reply, from whichever goroutine asked, and must return soon. Lesson 90.
	Heard func(Heard)
}

// Credentials give a request its bearer token, and another when the
// server says no to it. Lesson 27.
type Credentials interface {
	// Token is the token to send a request with now; "" sends no
	// Authorization.
	Token(ctx context.Context) (string, error)
	// Refresh is the token to send the request again with, now that the
	// server has rejected the token it was sent with (rejected) with a
	// 401. ErrNoRefresh: there is no other, and the 401 stands.
	Refresh(ctx context.Context, rejected string) (string, error)
}

// ErrNoRefresh is what Credentials that have no other token to give
// return from Refresh.
var ErrNoRefresh = errors.New("codexapi: no other token to try")

// Create makes one call: it sends req as one HTTP POST and waits for the
// whole reply. A status other than 200 OK comes back as an *APIError.
func (c *Client) Create(ctx context.Context, req ResponsesRequest) (*Response, error) {
	out, err := req.outgoing()
	if err != nil {
		return nil, err
	}
	c.trace(out.line(), out.body)

	resp, err := c.post(ctx, out)
	if err != nil {
		return nil, err
	}
	received := time.Now()
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	c.trace("← "+resp.Status, data)

	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp, data, received)
	}
	req.TurnState.take(resp) // Lesson 30
	var reply Response
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}
	return &reply, nil
}

// Lesson 31: one client, two APIs. A request to Responses and one to Chat
// Completions differ in where they go and in their body; how they go is
// the same: the provider's address, query, headers and key, the token
// tried again after a 401, the request's own headers, the turn's sticky
// routing, no redirect followed. So the client sends an outgoing, made
// from either kind of request, and knows no more of it than this.

// outgoing is one request as it goes over HTTP.
type outgoing struct {
	model     string // the one it asks for, if it asks for one (Lesson 90)
	path      string // after the base URL: "/responses", "/chat/completions"
	get       bool   // a GET, with no body: the model catalog's (Lesson 34)
	at        string // if set, the whole address, in place of the base URL's path (Lesson 34)
	body      []byte
	stream    bool        // the reply is to stream: Accept text/event-stream
	lite      bool        // Responses Lite's header (Lesson 25)
	header    http.Header // this request's own headers (Lesson 30)
	turnState *TurnState  // Lesson 30
}

// outgoing is req as it goes over HTTP: POST /responses, its body JSON.
func (req ResponsesRequest) outgoing() (outgoing, error) {
	if req.Warmup {
		return outgoing{}, ErrWarmupOverHTTP
	}
	body, err := json.Marshal(req)
	return outgoing{model: req.Model, path: "/responses", body: body, stream: req.Stream, lite: req.ResponsesLite,
		header: req.Header, turnState: req.TurnState}, err
}

// post sends out and returns the reply, whatever its
// status. The token is c.APIKey, or Auth's if there is Auth. A 401 to a
// token from Auth gets one more try, with the token Auth.Refresh gives:
// the token may have run out, or been revoked, since it was fetched. Once
// only: a server that says no to a new token too means it, and the 401
// stands. Codex tries once too (UnauthorizedRecovery in
// login/src/auth/manager.rs). Lesson 27.
func (c *Client) post(ctx context.Context, out outgoing) (*http.Response, error) {
	token := c.APIKey
	if c.Auth != nil {
		var err error
		if token, err = c.Auth.Token(ctx); err != nil {
			return nil, beforeSending{fmt.Errorf("get a token: %w", err)}
		}
	}
	resp, err := c.send(ctx, out, token)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || c.Auth == nil {
		return resp, err
	}
	fresh, err := c.Auth.Refresh(ctx, token)
	if errors.Is(err, ErrNoRefresh) {
		return resp, nil
	}
	data, rerr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if rerr != nil {
		return nil, rerr
	}
	c.trace("← "+resp.Status, data)
	if err != nil {
		return nil, fmt.Errorf("%w; and no new token: %w", apiError(resp, data, time.Now()), err)
	}
	if c.Trace != nil {
		fmt.Fprintln(c.Trace, out.line()+"  (again, with a new token)")
	}
	return c.send(ctx, out, fresh)
}

// send sends out with token: one HTTP POST.
func (c *Client) send(ctx context.Context, out outgoing, token string) (*http.Response, error) {
	httpReq, err := c.newRequest(ctx, out, token)
	if err != nil {
		return nil, err
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	// A request for the model follows no redirect, whichever client sends
	// it. The API sends none: one says the address is wrong (http for
	// https, a gateway's sign-in page), and followed, a 307 would send
	// the prompt on where nobody said to, a 302 would fetch a page that
	// is not a reply. Codex follows them (reqwest's default), unless the
	// request carries an account routing header. Lesson 29.
	noFollow := *httpClient
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	asked := time.Now()
	resp, err := noFollow.Do(httpReq)
	if err == nil {
		c.hears(Heard{Asked: asked, Got: time.Now(), Model: out.model, Header: resp.Header}) // Lesson 90
	}
	return resp, err
}

// newRequest is the POST of out to the server's out.path: the provider's
// query parameters on the address, its headers, the request's own (Lesson
// 30), then the client's own, token among them. Lesson 26.
func (c *Client) newRequest(ctx context.Context, out outgoing, token string) (*http.Request, error) {
	u, err := c.address(out.path)
	if out.at != "" {
		u, err = url.Parse(out.at) // the catalog's own address (Lesson 34)
	}
	if err != nil {
		return nil, err
	}
	method, body := http.MethodPost, io.Reader(bytes.NewReader(out.body))
	if out.get {
		method, body = http.MethodGet, nil
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	httpReq.Header = c.header(out.header, token)
	if out.turnState != nil {
		if token := out.turnState.Token(); token != "" {
			httpReq.Header.Set(TurnStateHeader, token) // back where the turn began (Lesson 30)
		}
	}
	if !out.get {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if out.stream {
		httpReq.Header.Set("Accept", "text/event-stream") // as Codex sends (codex-api/src/endpoint/responses.rs)
	}
	if out.lite {
		httpReq.Header.Set(ResponsesLiteHeader, "true") // Lesson 25
	}
	return httpReq, nil
}

// address is the server's path, the provider's query parameters on it
// (Lesson 26).
func (c *Client) address(path string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + path)
	if err != nil {
		return nil, err
	}
	if len(c.Query) > 0 {
		q := u.Query()
		for k, vs := range c.Query {
			for _, v := range vs {
				q.Add(k, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	return u, nil
}

// header is what every request to the server carries, a POST or a
// WebSocket's handshake (Lesson 32): the provider's headers (Lesson 26),
// the request's own over them (own, Lesson 30), the request's name
// (Lesson 30), the token.
func (c *Client) header(own http.Header, token string) http.Header {
	h := http.Header{}
	if c.Header != nil {
		h = c.Header.Clone()
		maps.DeleteFunc(h, func(_ string, vs []string) bool { return len(vs) == 0 })
	}
	for k, vs := range own { // this request's own: over the provider's (Lesson 30)
		if len(vs) == 0 {
			continue
		}
		h.Del(k)
		for _, v := range vs {
			h.Add(k, v)
		}
	}
	if c.RequestID != nil {
		h.Set(ClientRequestIDHeader, c.RequestID())
	}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

// line is the trace's line for sending out: the header Responses Lite
// adds shows there, as it is not in the body.
func (out outgoing) line() string {
	if out.get {
		return "→ GET " + out.path
	}
	if out.lite {
		return "→ POST " + out.path + "  " + ResponsesLiteHeader + ": true"
	}
	return "→ POST " + out.path
}

// trace writes a header line and a JSON body, indented when it is JSON.
func (c *Client) trace(header string, body []byte) {
	if c.Trace == nil {
		return
	}
	var pretty bytes.Buffer
	if json.Indent(&pretty, body, "", "  ") != nil {
		pretty.Reset()
		pretty.Write(body)
	}
	fmt.Fprintf(c.Trace, "%s\n%s\n", header, pretty.Bytes())
}

// APIError is a reply with a status other than 200 OK. Its body is
// {"error": {"message": …, "type": …, "param": …, "code": …}}.
type APIError struct {
	StatusCode int    `json:"-"`
	Type       string `json:"type"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	// Param names the request field at fault, when the server says:
	// "parallel_tool_calls", say. Lesson 25.
	Param string `json:"param"`
	// RetryAt is when the server said to try again, in a Retry-After
	// header; zero if it did not say. Lesson 15.
	RetryAt time.Time `json:"-"`
	// NoRetry is the header x-should-retry: false. It goes before RetryAt:
	// "stop retrying even if the response includes a delay" (OpenAI's rate
	// limits guide). The other value, true, changes nothing. Lesson 90.
	NoRetry bool `json:"-"`
	// ResetsAt and WindowMinutes come with the type usage_limit_reached,
	// when a ChatGPT plan has nothing left: when the window starts over,
	// in Unix seconds by the server's clock, and how long it is. Reached is
	// the header x-codex-rate-limit-reached-type: whose limit it is, in a
	// workspace. LimitName is what the limit is called that was reached, if
	// it is not the one most models have. Lesson 90.
	ResetsAt      int64  `json:"resets_at"`
	WindowMinutes int64  `json:"limit_window_minutes"`
	Reached       string `json:"-"`
	LimitName     string `json:"-"`
}

// Headers of a refusal. Lesson 90.
const (
	shouldRetryHeader  = "x-should-retry"
	retryAfterMSHeader = "retry-after-ms"
	reachedHeader      = "x-codex-rate-limit-reached-type"
	activeLimitHeader  = "x-codex-active-limit"
)

// refused puts in e what h, the headers of the refusal, says of it, received
// at received.
func (e *APIError) refused(h http.Header, received time.Time) {
	if ms, ok := parseMillis(h.Get(retryAfterMSHeader)); ok { // finer than Retry-After: it goes first
		e.RetryAt = received.Add(ms)
	}
	e.NoRetry = strings.EqualFold(h.Get(shouldRetryHeader), "false")
	e.Reached = strings.TrimSpace(h.Get(reachedHeader))
	if limit := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(h.Get(activeLimitHeader))), "_", "-"); limit != "codex" {
		e.LimitName = h.Get("x-" + limit + "-limit-name")
	}
}

func (e *APIError) Error() string {
	// Some errors come with "code": null; the type still says what kind.
	// A body that is not the API's says neither: then the status stands
	// alone, "HTTP 404: 404 page not found". Lesson 29.
	if kind := cmp.Or(e.Code, e.Type); kind != "" {
		return fmt.Sprintf("HTTP %d %s: %s", e.StatusCode, kind, e.Message)
	}
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
}

// apiError makes the error for a reply other than 200 OK, received at
// received, its body read: what the body says, and when the headers say to try
// again (Lesson 15), if at all (Lesson 90); for a redirect, where it pointed
// (Lesson 29).
func apiError(resp *http.Response, body []byte, received time.Time) *APIError {
	e := newAPIError(resp.StatusCode, body)
	e.RetryAt, _ = ParseRetryAfter(resp.Header.Get("Retry-After"), received)
	e.refused(resp.Header, received) // Lesson 90
	if loc, err := resp.Location(); err == nil && resp.StatusCode/100 == 3 {
		// A redirect, not followed (send): where it pointed is what to
		// know, not its page.
		e.Message = "redirected to " + loc.String() + ", not followed"
	}
	return e
}

func newAPIError(status int, body []byte) *APIError {
	e := &APIError{StatusCode: status, Message: strings.TrimSpace(string(body))}
	wrapper := struct {
		Error *APIError `json:"error"`
	}{e}
	_ = json.Unmarshal(body, &wrapper) // not JSON: Message stays the raw body
	return e
}
