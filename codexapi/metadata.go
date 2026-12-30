package codexapi

// Lesson 30: what goes with a request besides the prompt, for the server
// and not the model: which session asks, which turn, which installation.
// The names are those Codex sends (core/src/client.rs, codex-api's
// requests/headers.rs, core/src/responses_metadata.rs): a server reads
// them by these names, whoever the client is.
const (
	// SessionIDHeader is the session's id; ThreadIDHeader the
	// conversation's. A session of kcodex has one conversation: both are
	// its id. Codex's differ for a sub-agent, whose thread is its own and
	// whose session is the root's.
	SessionIDHeader = "session-id"
	ThreadIDHeader  = "thread-id"
	// ClientRequestIDHeader names one HTTP request, so that it can be
	// found in OpenAI's logs (Client.RequestID).
	ClientRequestIDHeader = "x-client-request-id"
	// TurnMetadataHeader is the turn's metadata, a JSON object in ASCII:
	// the ids again, what kind of request, the user's own keys. The same
	// JSON goes in the body's client_metadata, under the same key: that
	// one is the original, the header a copy for whoever reads headers
	// only (a gateway, a load balancer).
	TurnMetadataHeader = "x-codex-turn-metadata"
	// WindowIDHeader is the context window's id: the conversation's, a colon,
	// and how often a summary has taken its place. Of the requests with one id,
	// each starts with all of the one before, unless something else is changed
	// at the start. It is also the key in client_metadata. Lesson 95.
	WindowIDHeader = "x-codex-window-id"
	// InstallationIDKey is the client_metadata key of the installation's
	// id (config.InstallationID).
	InstallationIDKey = "x-codex-installation-id"
)
