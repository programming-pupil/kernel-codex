package codexapi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Lesson 34: the model catalog from the server. The catalog built into
// kcodex is the one of the release it follows; a server knows which
// models are out now, and which this key may use. It serves them at
// GET /models, in the catalog's own form ({"models": [...]}), not the
// public API's list of names. The reply's ETag names that version of
// the list; each reply to a request for the model names the version in
// force, in ModelsETagHeader, so a client learns that the list changed
// without asking again.

// ModelsETagHeader carries, on a reply to a request for the model, the
// ETag of the model catalog in force. Codex reads it off the headers of
// a POST's reply (codex-api/src/sse/responses.rs) and off a WebSocket's
// codex.response.metadata event.
const ModelsETagHeader = "X-Models-Etag"

// ModelsETag is the ETag of the model catalog in force, as a reply came
// with it (ModelsETagHeader). It comes first, before the reply's own
// events. Codex's ResponseEvent::ModelsEtag.
type ModelsETag struct {
	ETag string
}

func (ModelsETag) isEvent() {}

// ModelsReply is the server's model catalog: the body as it came, for the
// models package to read, and the reply's ETag, "" if none.
type ModelsReply struct {
	Body []byte
	ETag string
}

// ListModels fetches the model catalog: GET at, or, if at is "", the base
// URL's /models; the provider's query parameters (Query) and
// client_version=version on its address. version is the client's,
// major.minor.patch: a server serves the models a client of that version
// knows how to use. The token, the headers and the 401 tried again with a
// new token are as for a request for the model; no redirect is followed.
// A status other than 200 OK comes back as an *APIError. Codex's
// ModelsClient::list_models (codex-api/src/endpoint/models.rs); it never
// sends If-None-Match, nor does kcodex.
func (c *Client) ListModels(ctx context.Context, at, version string) (*ModelsReply, error) {
	out := outgoing{path: "/models", get: true}
	if at != "" {
		u, err := url.Parse(at)
		if err != nil || !u.IsAbs() {
			return nil, fmt.Errorf("model catalog URL %q: not an absolute URL", at)
		}
		q := u.Query()
		for k, vs := range c.Query {
			for _, v := range vs {
				q.Add(k, v)
			}
		}
		q.Set("client_version", version)
		u.RawQuery = q.Encode()
		out.path, out.at = u.Path, u.String()
	} else {
		u, err := c.address(out.path)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("client_version", version)
		u.RawQuery = q.Encode()
		out.at = u.String()
	}
	if c.Trace != nil {
		fmt.Fprintln(c.Trace, out.line())
	}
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
	return &ModelsReply{Body: data, ETag: resp.Header.Get("ETag")}, nil
}
