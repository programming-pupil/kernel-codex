package engine

import "github.com/programming-pupil/kernel-codex/codexapi"

// Lesson 36: a content filter may stop the answer the model is writing
// (model.ContentFiltered). Sent again as it was, the request would most
// likely be stopped again; so before it goes again, the turn tells the
// model, in the history: the next request is another one. What the reply
// had delivered stays, as it does for any reply cut short. Codex does the
// same (handle_response_stream_error in core/src/responses_retry.rs), and
// tells the model each time a filter stops it.

// ContentFilterGuidance is what the model is told: Codex's words
// (CONTENT_FILTER_GUIDANCE in prompts/src/model_messages.rs). In Codex a
// model's catalog entry may give its own (model_messages.
// content_filter_guidance, up to 512 bytes); kcodex's catalog does not.
const ContentFilterGuidance = "Your previous response was blocked by a content filter. " +
	"Do not treat this as a transient failure or try to reproduce or work around the blocked content " +
	"through repeated attempts, altered formatting, splitting, encoding, tools, subagents, or later wakes. " +
	"Briefly explain the limitation and offer a permitted alternative. Continue unrelated authorized work."

// contentFilterGuidance is the message that tells it: a developer message,
// between the tags Codex puts it in.
func contentFilterGuidance() codexapi.Item {
	return codexapi.DeveloperMessage("<content_filter_guidance>\n" + ContentFilterGuidance + "\n</content_filter_guidance>")
}
