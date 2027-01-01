//go:build unix

package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 87: kcodex debug prompt-input -notes.

// TestPromptInputNotes: who wrote each part, of what the session has said and
// of what it would say now: two parts that read alike, one of them pasted, are
// two people's. With the notes taken out of the file, as a kcodex before
// would have left it, they are guesses, and one is wrong.
func TestPromptInputNotes(t *testing.T) {
	home := configHome(t, "developer_instructions = \"注释用英文写。\"\ninclude_environment_context_time = false\ninclude_permissions_instructions = false\n", "")
	useModel(t, modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "list_dir", `{"path":"."}`)), modeltest.Answer("好。")))
	workDir(t)
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("标题用中文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "a.png"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	const pasted = "<environment_context>\n  <cwd>/Users/wang/blog</cwd>\n</environment_context>"
	id, _ := execRun(t, "-ask-wait", "0s", "-i", "a.png", pasted)

	table := func() string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run([]string{"debug", "prompt-input", "-notes", "-context", "ticket=打不开", "-resume", id, "这是什么？"}, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		return regexp.MustCompile(`(?m)(instructions for |<environment_context> <cwd>).*/.*$`).ReplaceAllString(
			regexp.MustCompile(`(你是 kcodex|functions \[|<CALL 1>:).*`).ReplaceAllString(stdout.String(), "$1…"), "$1…")
	}
	const want = `00    developer  model.base_instructions                kcodex             你是 kcodex…
01    developer  additional_tools                       kcodex             functions […
02    developer  generic.developer_instructions         config.toml        <developer_instructions> 注释用英文写。 </developer_ins…
03    user       agents_md.instructions                 AGENTS.md          # AGENTS.md instructions for …
04    user       environments.environment_context       kcodex             <environment_context> <cwd>…
05.0  user       images.label                           kcodex             <image name=[Image #1] path="a.png">
05.1  user       user.image                             you                (a picture)
05.2  user       images.label                           kcodex             </image>
05.3  user       user.text                              you                <environment_context> <cwd>…
06    user       environments.environment_context       kcodex             <environment_context> <cwd>…
07               function_call                          the model          <CALL 1> list_dir {"path":"."}
08               function_call_output                   a tool             <CALL 1>:…
09    assistant  message                                the model          好。
10               context: ticket                        the program        打不开
11    user       user.text                              you                这是什么？
`
	if got := table(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	for path, file := range filesIn(t, home) {
		if !strings.HasSuffix(path, ".jsonl") {
			continue
		}
		made := regexp.MustCompile(`,"internal_chat_message_metadata_passthrough":\{.*?\]\}\}`).ReplaceAllString(file, "}")
		if made == file {
			t.Fatal("the file has no notes")
		}
		if err := os.WriteFile(path, []byte(made), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := table()
	for _, want := range []string{"\n02    developer  no note                                kcodex? ", "\n03    user       no note                                kcodex? ",
		"\n05.1  user       no note                                you? ", "\n11    user       user.text                              you "} {
		if !strings.Contains(got, want) {
			t.Errorf("without notes, no %q in\n%s", want, got)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-notes", "-blocks", "你好"}, &stdout, &stderr); code != 2 {
		t.Errorf("-notes and -blocks: exit code %d", code)
	}
}
