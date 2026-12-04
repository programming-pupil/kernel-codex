package codexapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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
}

// Create makes one call: it sends req as one HTTP POST and waits for the
// whole reply. A status other than 200 OK comes back as an *APIError.
func (c *Client) Create(ctx context.Context, req ResponsesRequest) (*Response, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	c.trace(postLine(req), body)

	httpReq, err := c.newRequest(ctx, body, req)
	if err != nil {
		return nil, err
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(httpReq)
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
	var out Response
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}
	return &out, nil
}

// newRequest is the POST of body, made from req, to the server's
// /responses: the provider's query parameters on the address, its headers,
// then the client's own. Lesson 26.
func (c *Client) newRequest(ctx context.Context, body []byte, req ResponsesRequest) (*http.Request, error) {
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + "/responses")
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
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if c.Header != nil {
		httpReq.Header = c.Header.Clone()
		maps.DeleteFunc(httpReq.Header, func(_ string, vs []string) bool { return len(vs) == 0 })
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream") // as Codex sends (codex-api/src/endpoint/responses.rs)
	}
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	setLite(httpReq, req)
	return httpReq, nil
}

// setLite sets ResponsesLiteHeader on httpReq if req asks for it. Lesson 25.
func setLite(httpReq *http.Request, req ResponsesRequest) {
	if req.ResponsesLite {
		httpReq.Header.Set(ResponsesLiteHeader, "true")
	}
}

// postLine is the trace's line for sending req: the header Responses Lite
// adds shows there, as it is not in the body.
func postLine(req ResponsesRequest) string {
	if req.ResponsesLite {
		return "→ POST /responses  " + ResponsesLiteHeader + ": true"
	}
	return "→ POST /responses"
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
}

func (e *APIError) Error() string {
	// Some errors come with "code": null; the type still says what kind.
	return fmt.Sprintf("HTTP %d %s: %s", e.StatusCode, cmp.Or(e.Code, e.Type), e.Message)
}

// apiError makes the error for a reply other than 200 OK, received at
// received, its body read: what the body says, and when the Retry-After
// header says to try again (Lesson 15).
func apiError(resp *http.Response, body []byte, received time.Time) *APIError {
	e := newAPIError(resp.StatusCode, body)
	e.RetryAt, _ = ParseRetryAfter(resp.Header.Get("Retry-After"), received)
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
