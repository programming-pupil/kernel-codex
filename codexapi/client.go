package codexapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultBaseURL is where requests go unless told otherwise. Like Codex
// (model-provider-info/src/lib.rs), the base URL runs up to and including
// /v1, and the client adds the path /responses.
const DefaultBaseURL = "https://api.openai.com/v1"

// Client sends requests to one Responses API server.
type Client struct {
	BaseURL string       // e.g. DefaultBaseURL
	APIKey  string       // sent as "Authorization: Bearer <key>"; never traced
	HTTP    *http.Client // nil means http.DefaultClient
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
	c.trace("→ POST /responses", body)

	url := strings.TrimRight(c.BaseURL, "/") + "/responses"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	c.trace("← "+resp.Status, data)

	if resp.StatusCode != http.StatusOK {
		return nil, newAPIError(resp.StatusCode, data)
	}
	var out Response
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode reply: %w", err)
	}
	return &out, nil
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
}

func (e *APIError) Error() string {
	// Some errors come with "code": null; the type still says what kind.
	return fmt.Sprintf("HTTP %d %s: %s", e.StatusCode, cmp.Or(e.Code, e.Type), e.Message)
}

func newAPIError(status int, body []byte) *APIError {
	e := &APIError{StatusCode: status, Message: strings.TrimSpace(string(body))}
	wrapper := struct {
		Error *APIError `json:"error"`
	}{e}
	_ = json.Unmarshal(body, &wrapper) // not JSON: Message stays the raw body
	return e
}
