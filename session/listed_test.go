package session

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/readonly"
)

// TestLooksOffer: the model reads what runs at once, and that nobody can let the rest run
// where nobody can.
func TestLooksOffer(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(*Config)
		want   string
		only   bool
	}{
		"asked":           {nil, "For any other the user is asked", false},
		"nobody":          {func(c *Config) { c.Approvals = ApprovalsNobody }, "Nobody is here to agree", true},
		"never":           {func(c *Config) { c.Approval = ApprovalNever }, "Nobody is here to agree", true},
		"everything runs": {func(c *Config) { c.Approvals = ApprovalsOff }, "", false},
		"an empty list":   {func(c *Config) { c.ReadOnly = &readonly.List{} }, "", false},
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		s, _ := shelled(t, m, func(c *Config) {
			if tt.change != nil {
				tt.change(c)
			}
			if c.OnlyLooks() != tt.only {
				t.Errorf("%s: only looks %t", name, !tt.only)
			}
		})
		hears(t, s, "你好")
		spec := m.Prompts()[0].Tools[0]
		if has := strings.Contains(spec.Description, "A line runs at once"); has != (tt.want != "") || !strings.Contains(spec.Description, tt.want) {
			t.Errorf("%s: %s", name, spec.Description)
		}
	}
}
