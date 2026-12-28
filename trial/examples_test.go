package trial

import (
	"strings"
	"testing"
)

// TestExamples: the trials in examples/compare can be read, and their
// judges get right what they know.
func TestExamples(t *testing.T) {
	for _, name := range []string{"run-tests", "new-tasks"} {
		tr, err := Read("../examples/compare/" + name + ".toml")
		if err != nil {
			t.Error(err)
			continue
		}
		for _, task := range tr.Tasks {
			if n := len(task.Input); n < 5 || task.Input[0].Role != "user" || task.Input[n-1].Type == "message" {
				t.Errorf("%s: %s: %d items: from what the user asks to what a tool gave back", name, task.Name, n)
			}
		}
	}
}

// TestSystemExample: the one that says where the model works; a is told all
// but the system. Lesson 80.
func TestSystemExample(t *testing.T) {
	tr, err := Read("../examples/compare/system.toml")
	if err != nil {
		t.Fatal(err)
	}
	reqs, err := tr.Requests(base())
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 18 {
		t.Errorf("%d requests, want 18", len(reqs))
	}
	for _, r := range reqs {
		told := r.Prompt.Input[len(base().Input)].Content[0].Text
		if strings.Contains(told, "<os>") != (r.Version == "b") || !strings.Contains(told, "  <cwd>/work/shop</cwd>\n") || !strings.Contains(told, "  <timezone>Asia/Tokyo</timezone>\n") {
			t.Errorf("%s is told\n%s", tr.name(r), told)
		}
	}
}
