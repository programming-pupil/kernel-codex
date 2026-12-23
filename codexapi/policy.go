package codexapi

// Lesson 36: a reply that a safety check stopped ends with one of these
// codes, in the stream: the request, or what the model was writing, was
// judged too risky to answer. Some servers leave the message out; Codex
// then says these words (parse_terminal_provider_error in codex-api/src/
// error.rs), and so does kcodex, so the user learns why there is no
// answer. Sent again, the request is checked again, and stopped again:
// model.Classify never retries these.
var policyMessages = map[string]string{
	"cyber_policy":                  "This request has been flagged for possible cybersecurity risk.",
	"bio_policy":                    "This content was flagged for possible biological risk.",
	"content_policy_violation":      "The input was rejected by the content policy.",
	"misalignment_policy_violation": "This request was blocked due to a misalignment policy violation.",
	// Lesson 37: stopped by the workspace's own hook, or for the access
	// program asked for. Codex's words again (codex-api/src/error.rs).
	"inference_hook_denied":      "Your workspace inference hook blocked this request.",
	"invalid_access_program":     "The requested access program cannot be used with this model.",
	"unsupported_access_program": "The requested access program cannot be used with this model.",
	"access_program_not_enabled": "The requested access program is not enabled.",
}
