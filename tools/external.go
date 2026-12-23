// Lesson 48: tools whose schema someone else wrote.

package tools

import (
	"encoding/json"
	"fmt"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools/jsonschema"
)

// ExternalSchema is the schema of a tool someone else wrote, made ready
// to send: a service a library user wraps, later a host program's tools
// (dynamic tools) and an MCP server's. It has two copies, one to send and
// one to check against.
type ExternalSchema struct {
	// Full is the schema normalized (jsonschema.Normalize): one way of
	// writing it, the definitions nothing uses gone. A call's arguments
	// are checked against it.
	Full json.RawMessage
	// Sent is Full cut down to the budget (jsonschema.Compact): what goes
	// into every request. It is Full when Full fits.
	Sent json.RawMessage
	// Changes are what normalizing changed, Passes what compacting took
	// out, pass by pass: what the model will not see.
	Changes []jsonschema.Change
	Passes  []jsonschema.Pass
}

// PrepareSchema normalizes schema and compacts it to budget bytes (0 is
// jsonschema.DefaultBudget, Codex's 5,000; below 0, it is not compacted,
// as Codex does for a schema it trusts). A schema that cannot be the
// arguments of a tool (not an object, only null, not JSON) is an error:
// Codex leaves such an MCP tool out, and refuses such a dynamic tool when
// the session starts.
func PrepareSchema(schema json.RawMessage, budget int) (ExternalSchema, error) {
	full, changes, err := jsonschema.Normalize(schema)
	if err != nil {
		return ExternalSchema{}, fmt.Errorf("tools: %w", err)
	}
	s := ExternalSchema{Full: full, Sent: full, Changes: changes}
	if budget == 0 {
		budget = jsonschema.DefaultBudget
	}
	if budget > 0 {
		if s.Sent, s.Passes, err = jsonschema.Compact(full, budget); err != nil {
			return ExternalSchema{}, fmt.Errorf("tools: %w", err)
		}
	}
	return s, nil
}

// Spec returns the description of a function tool called name with this
// schema, for a Tool (New) that hands its calls on to whoever wrote it.
//
// It is never strict: strict mode takes only schemas written its way, and
// refuses the whole request for one that is not (Lesson 47); a schema
// from elsewhere is seldom written that way, and normalizing does not
// make it so. Codex sends every tool with "strict": false.
//
// Its Parameters are Sent. When compacting cut Full down, FullParameters
// is Full: Registry.Run checks a call's arguments against the whole
// schema, so that what the model got wrong in the parts it was not shown
// comes back to it, where it is, before the call goes anywhere. The model
// pays for the parts it was not shown only when it gets them wrong.
func (s ExternalSchema) Spec(name, description string) codexapi.Tool {
	spec := codexapi.Tool{Type: "function", Name: name, Description: description, Parameters: s.Sent}
	if len(s.Passes) > 0 {
		spec.FullParameters = s.Full
	}
	return spec
}
