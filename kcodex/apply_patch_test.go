package kcodex_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestApplyPatch, at both layers: the model's patch is wrong at first; what
// it reads then says what the file has, and the next one fits. Lesson 55.
func TestApplyPatch(t *testing.T) {
	const update = "*** Begin Patch\n*** Update File: sub/a.txt\n@@\n one\n-%\n+TWO\n*** End Patch"
	arguments := func(old string) string {
		args, _ := json.Marshal(map[string]string{"input": strings.Replace(update, "%", old, 1)})
		return string(args)
	}
	for _, l := range kcodextest.Layers {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "sub"), 0o777); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "sub", "a.txt")
		if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o666); err != nil {
			t.Fatal(err)
		}
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l,
			Config: kcodex.Config{BypassApprovals: true, Cwd: dir, Tools: []kcodex.Tool{kcodex.ApplyPatch()}}},
			modeltest.Calls(modeltest.Call("c1", "apply_patch", arguments("2"))),
			modeltest.Calls(modeltest.Call("c2", "apply_patch", arguments("two"))),
			modeltest.Answer("改好了。"))
		if _, err := h.Run("把 two 改成大写"); err != nil {
			t.Fatal(err)
		}
		var outputs []string
		for _, it := range h.Prompts()[2].Input {
			if it.Type == "function_call_output" {
				outputs = append(outputs, it.Output)
			}
		}
		want := []string{
			"error: apply_patch verification failed: Failed to find expected lines in sub/a.txt:\none\n2\n" +
				"Line 1 on comes closest, but line 2 is not\n2\nbut\ntwo\nNo files were changed",
			"Success. Updated the following files:\nM sub/a.txt\n",
		}
		if strings.Join(outputs, "\n--\n") != strings.Join(want, "\n--\n") {
			t.Errorf("%s: the model read\n%q\nwant\n%q", l, outputs, want)
		}
		if data, _ := os.ReadFile(file); string(data) != "one\nTWO\n" {
			t.Errorf("%s: a.txt is %q", l, data)
		}
	}
}
