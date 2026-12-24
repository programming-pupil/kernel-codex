package tools_test

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// TestFinishesOnCancel: a tool says it finishes its calls itself, and the
// registry finds it however it was wrapped: in a namespace, run alongside
// others, either way round. Wrapping it does not lose that it may run
// alongside others either. Lesson 49.
func TestFinishesOnCancel(t *testing.T) {
	tool := func(name string) tools.Tool {
		return tools.New(codexapi.Tool{Type: "function", Name: name}, func(context.Context, struct{}) (string, error) { return "", nil })
	}
	r := tools.MustRegistry(append([]tools.Tool{
		tools.FinishOnCancel(tool("send_email")),
		tools.FinishOnCancel(tools.Parallel(tool("notify"))),
		tools.Parallel(tools.FinishOnCancel(tool("ping"))),
		tool("read_mail"),
	}, tools.Namespaced("crm", "The CRM.", tools.FinishOnCancel(tool("update")))...)...)
	tests := []struct {
		name               string
		finishes, parallel bool
	}{
		{"send_email", true, false},
		{"notify", true, true},
		{"ping", true, true},
		{"read_mail", false, false},
		{"crm.update", true, false},
		{"nope", false, false},
	}
	for _, tt := range tests {
		if got := r.FinishesOnCancel(tt.name); got != tt.finishes {
			t.Errorf("FinishesOnCancel(%q) = %v, want %v", tt.name, got, tt.finishes)
		}
		if got := r.Parallel(tt.name); got != tt.parallel {
			t.Errorf("Parallel(%q) = %v, want %v", tt.name, got, tt.parallel)
		}
	}
}
