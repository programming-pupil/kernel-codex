package codexapi

// Lesson 35: the model changes between two turns, and the history keeps
// what the old one wrote: its reasoning, encrypted, which only the server
// can read. The server decides whether the new model may read it. If not,
// it leaves the item out of what the model sees, refuses nothing, and
// says so in the reply: InputTransformations. The history is not changed:
// back on the old model, the same items count again.

// DroppedReasoning counts the reasoning items the server left out of the
// input of r, by reason, as InputTransformations says: "model_mismatch"
// for those another model wrote, say. A removal that gives no reason
// counts as "other"; changes that are not removals, and items that are not
// reasoning, are not counted. nil if none were left out.
//
// Codex counts them the same way (reasoning_removals in codex-api/src/
// sse/responses.rs), for two metrics, and changes nothing either. It folds
// reasons it does not know into "other", to keep the metrics few; kcodex
// prints them for a person, as the server wrote them.
func (r *Response) DroppedReasoning() map[string]int {
	var n map[string]int
	for _, t := range r.InputTransformations {
		if t.Type != "reasoning" || t.Action != "removed" {
			continue
		}
		reason := t.Reason
		if reason == "" {
			reason = "other"
		}
		if n == nil {
			n = map[string]int{}
		}
		n[reason]++
	}
	return n
}
