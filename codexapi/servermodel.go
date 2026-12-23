package codexapi

import (
	"net/http"
	"strings"
)

// Lesson 36: the model that answered. A request names a model, and the
// server may hand it to another one: Codex's backend does, for an account
// flagged for high-risk cyber activity. The server then says which model
// wrote the reply, in ServerModelHeader. Nothing else in the reply says so:
// the official API's response.model is the name the request gave.

// ServerModelHeader names the model that wrote the reply. Codex reads it
// off the headers of a POST's 200 OK, off a WebSocket handshake's 101, and
// off the headers some events carry: response.headers, or, on a WebSocket's
// metadata events, the event's own headers (OPENAI_MODEL_HEADER and
// response_model in codex-api/src/sse/responses.rs). In events it also
// answers to x-openai-model. Header names are the same in any letter case:
// it is spelt the way Go writes it, so that a literal http.Header holding
// it is found by Get.
const ServerModelHeader = "Openai-Model"

// ServerModel says which model the server says wrote the reply
// (ServerModelHeader), as it was written: comparing it with the model asked
// for is the engine's job. Codex's ResponseEvent::ServerModel.
type ServerModel struct {
	Model string
}

func (ServerModel) isEvent() {}

// serverModelIn is the model named among headers as an event carries them:
// a JSON object, the name of each header in any letter case, its value a
// string or a list whose first value is one. "" if none.
func serverModelIn(headers map[string]any) string {
	for k, v := range headers {
		if !strings.EqualFold(k, ServerModelHeader) && !strings.EqualFold(k, "x-"+ServerModelHeader) {
			continue
		}
		switch v := v.(type) {
		case string:
			return v
		case []any:
			if len(v) > 0 {
				if s, ok := v[0].(string); ok {
					return s
				}
			}
		}
	}
	return ""
}

// serverModelFirst is the ServerModel a reply's headers carry, if any: it
// comes before the reply's own events.
func serverModelFirst(h http.Header) []Event {
	return serverModelNamed(h.Get(ServerModelHeader))
}

// serverModelNamed is a ServerModel for m, none if m is "".
func serverModelNamed(m string) []Event {
	if m == "" {
		return nil
	}
	return []Event{ServerModel{Model: m}}
}
