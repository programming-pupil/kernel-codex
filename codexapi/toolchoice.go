package codexapi

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The three modes of tool_choice. Lesson 49.
const (
	// ToolChoiceAuto lets the model choose: no call, one, or several.
	// It is the API's default, and the only value Codex sends.
	ToolChoiceAuto = "auto"
	// ToolChoiceNone lets the model call nothing, with the tools still
	// sent: the request's head stays as it was, and the server's cache
	// of it still serves (OpenAI's prompt caching guide says to do this
	// instead of taking the tools out).
	ToolChoiceNone = "none"
	// ToolChoiceRequired makes the model call at least one tool.
	ToolChoiceRequired = "required"
)

// ToolChoice says which tools the model may call in its next reply:
// the request's tool_choice. Nil leaves the field out, and the server
// takes "auto". Lesson 49.
//
//   - Mode alone is sent as a string: "auto", "none" or "required".
//   - Function names one function the model must call, and only it:
//     {"type":"function","name":...}. Mode is then not used. It may name
//     a custom tool: then the type is "custom" (Lesson 56, For).
//   - Allowed names the only functions the model may call, with all the
//     tools still sent: {"type":"allowed_tools","mode":...,"tools":[...]}.
//     Mode is "auto" (may call one of them) or "required" (must).
//
// The API has more kinds, for its own hosted tools and MCP servers;
// kcodex sends none of them.
type ToolChoice struct {
	Mode     string
	Function string
	Allowed  []string

	// custom are the names in Function and Allowed that are custom tools
	// among the tools of the request (For). Lesson 56.
	custom []string
}

// For is c as a request with tools sends it: a name is sent with the type
// its tool has, "function" or "custom", and the same name may be the one
// for one model and the other for the next (apply_patch, Lesson 56). c is
// left as it was.
func (c *ToolChoice) For(tools []Tool) *ToolChoice {
	if c == nil {
		return nil
	}
	d := *c
	d.custom = nil
	for _, t := range tools {
		if t.Type == "custom" && (t.Name == c.Function || slices.Contains(c.Allowed, t.Name)) {
			d.custom = append(d.custom, t.Name)
		}
	}
	return &d
}

// TypeOf is the type c sends name with: "custom" or "function".
func (c *ToolChoice) TypeOf(name string) string {
	if slices.Contains(c.custom, name) {
		return "custom"
	}
	return "function"
}

// MarshalJSON writes c the way the API takes it.
func (c ToolChoice) MarshalJSON() ([]byte, error) {
	mode := c.Mode
	if mode == "" {
		mode = ToolChoiceAuto
	}
	switch {
	case c.Function != "":
		return json.Marshal(struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}{c.TypeOf(c.Function), c.Function})
	case c.Allowed != nil:
		type ref struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		tools := make([]ref, len(c.Allowed))
		for i, n := range c.Allowed {
			tools[i] = ref{c.TypeOf(n), n}
		}
		return json.Marshal(struct {
			Type  string `json:"type"`
			Mode  string `json:"mode"`
			Tools []ref  `json:"tools"`
		}{"allowed_tools", mode, tools})
	}
	return json.Marshal(mode)
}

// UnmarshalJSON reads c back from the request: the fake servers do, and
// the requests kcodex saves. A kind kcodex does not send is an error.
func (c *ToolChoice) UnmarshalJSON(b []byte) error {
	var mode string
	if json.Unmarshal(b, &mode) == nil {
		*c = ToolChoice{Mode: mode}
		return nil
	}
	var v struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Mode  string `json:"mode"`
		Tools []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v.Type {
	case "function":
		*c = ToolChoice{Function: v.Name}
	case "custom": // Lesson 56
		*c = ToolChoice{Function: v.Name, custom: []string{v.Name}}
	case "allowed_tools":
		*c = ToolChoice{Mode: v.Mode, Allowed: []string{}}
		for _, t := range v.Tools {
			switch t.Type {
			case "function":
			case "custom": // Lesson 56
				c.custom = append(c.custom, t.Name)
			default:
				return fmt.Errorf("tool_choice: allowed tool of type %q: kcodex names functions only", t.Type)
			}
			c.Allowed = append(c.Allowed, t.Name)
		}
	default:
		return fmt.Errorf("tool_choice of type %q: kcodex sends none", v.Type)
	}
	return nil
}

// Forces reports whether c makes the model call a tool: "required", a
// named function, or allowed tools with mode "required". Kept after the
// model has called, it leaves the model no way to answer: in Lesson 49's
// experiment it wrote the same answer 49 times in one reply, and called
// nothing, until the server cut the reply off (max_messages). The engine
// drops such a choice once a reply has calls in it, as OpenAI's Agents
// SDK does (reset_tool_choice).
func (c *ToolChoice) Forces() bool {
	if c == nil {
		return false
	}
	return c.Function != "" || c.Mode == ToolChoiceRequired
}

// Check reports what the server would refuse c for, with these tools,
// before it is sent. The two the server was seen to refuse are worded as
// it words them; the rest are kcodex's own checks.
func (c *ToolChoice) Check(tools []Tool) error {
	if c == nil {
		return nil
	}
	switch c.Mode {
	case "", ToolChoiceAuto, ToolChoiceNone, ToolChoiceRequired:
	default:
		return toolChoiceError(fmt.Sprintf("unknown tool_choice mode %q: use auto, none or required", c.Mode))
	}
	if c.Function != "" && c.Allowed != nil {
		return toolChoiceError("tool_choice names one function and allowed tools: give one of the two")
	}
	if c.Function != "" && c.Mode != "" {
		return toolChoiceError("tool_choice names a function and a mode: a named function is always called; leave the mode out")
	}
	if c.Allowed != nil && c.Mode == ToolChoiceNone {
		return toolChoiceError(`allowed tools with mode "none": use mode auto or required, or tool_choice "none" alone`)
	}
	var names []string
	for _, t := range tools {
		if t.Type == "function" || t.Type == "custom" {
			names = append(names, t.Name)
		}
	}
	switch {
	case c.Mode == ToolChoiceRequired && c.Allowed == nil && len(tools) == 0:
		// The server's words.
		return toolChoiceError("Tool choice 'required' must be specified with 'tools' parameter.")
	case c.Function != "" && !slices.Contains(names, c.Function):
		// The server's words. A function inside a namespace is not one
		// of them: the server does not find it by its own name, and
		// refuses a namespace field in tool_choice.
		return toolChoiceError(fmt.Sprintf("Tool choice '%s' not found in 'tools' parameter.", c.Function))
	case c.Allowed != nil && len(c.Allowed) == 0:
		return toolChoiceError("allowed tools names no tool")
	}
	var missing []string
	for _, n := range c.Allowed {
		if !slices.Contains(names, n) {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return toolChoiceError("allowed tools not among the functions sent: " + strings.Join(missing, ", "))
	}
	return nil
}

// toolChoiceError is what Check returns: the server's sentences end in a
// period, which an error string built with errors.New should not.
type toolChoiceError string

func (e toolChoiceError) Error() string { return string(e) }
