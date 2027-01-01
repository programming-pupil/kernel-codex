package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
)

// catalogWith writes the built-in catalog, with prefixes for the tools'
// descriptions in gpt-6-luna's entry, and returns the -c that names it.
func catalogWith(t *testing.T, prefixes map[string]string) string {
	t.Helper()
	c := models.BundledCatalog()
	prompt := "你是 kcodex。" // an entry in a file has to have one (Lesson 78)
	for i := range c.Models {
		c.Models[i].ModelMessages.InstructionsTemplate = &prompt
		if c.Models[i].Slug == "gpt-6-luna" {
			c.Models[i].ModelMessages.Tools.Prefixes = prefixes
		}
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/catalog.json"
	if err := os.WriteFile(path, b, 0o666); err != nil {
		t.Fatal(err)
	}
	return "model_catalog_json=" + path
}

// TestDebugToolsAreExecs: what debug tools prints is what exec sends, for
// each kind of model: one with prefixes and patches as text, one that gets
// no such thing. Lesson 58.
func TestDebugToolsAreExecs(t *testing.T) {
	workDir(t)
	catalog := catalogWith(t, map[string]string{"apply_patch": "Make every change to a file with this tool."})
	for _, name := range []string{"gpt-6-luna", "gpt-5.5", "someone-elses"} {
		args := []string{"-yolo", "-c", "tools.update_plan.enabled=true", "-c", catalog}
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"exec"}, args...), "-m", name, "你好"), &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exec: exit code = %d, stderr: %s", name, code, stderr.String())
		}
		stdout.Reset()
		if code := run(append(append([]string{"debug", "tools", "-json"}, args...), name), &stdout, &stderr); code != 0 {
			t.Fatalf("%s: debug tools: exit code = %d, stderr: %s", name, code, stderr.String())
		}
		sent, err := json.MarshalIndent(m.Prompts()[0].Tools, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(stdout.String()); got != string(sent) {
			t.Errorf("%s: debug tools prints\n%s\nexec sends\n%s", name, got, sent)
		}
		if has := strings.Contains(string(sent), "Make every change"); has != (name == "gpt-6-luna") {
			t.Errorf("%s: the prefix is there: %t", name, has)
		}
	}
}

// TestDebugTools: for a person: a tool's size, its description, its
// parameters, the ones a call must have marked. No key is needed; prefixes
// too long are left out, with a warning, as in a turn.
func TestDebugTools(t *testing.T) {
	workDir(t)
	t.Setenv("OPENAI_API_KEY", "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "tools", "-disable", "read_only_commands", "-c", catalogWith(t, map[string]string{"list_dir": strings.Repeat("x", 255)}), "gpt-6-luna"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `gpt-6-luna gets 4 tools, 1,722 bytes in every request

read_file (function, 717 bytes)
  读取工作目录里的一个文本文件，或者存下来的一份工具输出。太长的只给开头和结尾：先用 find 搜，再用 offset、limit 读一段。
  - path* string: 相对工作目录的路径，比如 go.mod；存下来的工具输出写完整路径
  - find string: 只要含有这段文字的行，每行前面带行号，大小写要一致
  - offset integer: 从第几行开始，第一行是 1
  - limit integer: 最多要几行

list_dir (function, 356 bytes)
  列出工作目录里一个目录下的文件和子目录，一行一个，子目录后面带 /。
  - path* string: 相对工作目录的路径，工作目录本身写 .

clock (namespace, 278 bytes)
  Tools for reading and waiting on time.

clock.curr_time (function)
  Return the current time in UTC.

view_image (function, 371 bytes)
  View a local image file from the filesystem when visual inspection is needed. Use this for images already available on disk.
  - path* string: Local filesystem path to an image file.
`
	if got := stdout.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if want := "kcodex: warning: the prefixes for the tools' descriptions take 257 bytes, more than 256\n"; stderr.String() != want {
		t.Errorf("stderr %q, want %q", stderr.String(), want)
	}
}

// TestParametersOf: in the schema's order, * for the required ones, the
// values an enum takes in place of its type; one with no description says
// so.
func TestParametersOf(t *testing.T) {
	got := parametersOf(json.RawMessage(`{"type":"object","properties":{
		"title":{"type":"string","description":"One line."},
		"priority":{"type":"string","enum":["P0","P1"]},
		"due":{"type":["string","null"],"description":"A date."},
		"any":{}},"required":["priority","title"]}`))
	want := []string{
		`title* string: One line.`,
		`priority* ["P0" "P1"]: (says nothing of itself)`,
		`due [string null]: A date.`,
		`any: (says nothing of itself)`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestToolsSayWhatTheyAre: each tool kcodex gives a model says what it
// does, and each parameter what it is. All the model knows is what is
// written there.
func TestToolsSayWhatTheyAre(t *testing.T) {
	var cfg config.ToolsConfig
	cfg.UpdatePlan.Enabled = true
	for _, tool := range execToolList(nil, true, cfg) {
		spec := tool.Spec()
		if strings.TrimSpace(spec.Description) == "" {
			t.Errorf("%s has no description", spec.Name)
		}
		for _, p := range parametersOf(spec.Parameters) {
			if strings.HasSuffix(p, "(says nothing of itself)") {
				t.Errorf("%s: %s", spec.Name, p)
			}
		}
	}
}
