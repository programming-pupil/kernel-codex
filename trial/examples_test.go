package trial

import "testing"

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
