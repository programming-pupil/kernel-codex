package engine

import "github.com/programming-pupil/kernel-codex/fragment"

// Lesson 36: a content filter may stop the answer the model is writing
// (model.ContentFiltered). Sent again as it was, the request would most
// likely be stopped again; so before it goes again, the turn tells the
// model, in the history: the next request is another one. What the reply
// had delivered stays, as it does for any reply cut short. Codex does the
// same (handle_response_stream_error in core/src/responses_retry.rs), and
// tells the model each time a filter stops it.

// ContentFilterGuidance is what the model is told, unless its catalog entry
// has other words (Config.FilterGuidance). They are in package fragment,
// with all kcodex says (Lesson 76).
const ContentFilterGuidance = fragment.ContentFilterGuidance
