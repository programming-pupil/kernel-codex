package session

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/readonly"
)

// TestLooksOffer: the model reads what runs at once. What it reads of it is the same
// whatever the approval policy is, to the byte: Lesson 113.
func TestLooksOffer(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*Config)
		want   string
	}{
		"asked":           {nil, "Any other needs the user's go-ahead"},
		"nobody":          {func(c *Config) { c.Approvals = ApprovalsNobody }, "Any other needs the user's go-ahead"},
		"never":           {func(c *Config) { c.Approval = ApprovalNever }, "Any other needs the user's go-ahead"},
		"everything runs": {func(c *Config) { c.Approvals = ApprovalsOff }, ""},
		"an empty list":   {func(c *Config) { c.ReadOnly = &readonly.List{} }, ""},
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		s, _ := shelled(t, m, func(c *Config) {
			if tt.change != nil {
				tt.change(c)
			}
		})
		hears(t, s, "你好")
		spec := m.Prompts()[0].Tools[0]
		if has := strings.Contains(spec.Description, "A line runs at once"); has != (tt.want != "") || !strings.Contains(spec.Description, tt.want) {
			t.Errorf("%s: %s", name, spec.Description)
		}
	}
}
