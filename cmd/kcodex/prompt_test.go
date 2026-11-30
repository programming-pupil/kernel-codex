package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// The tests never read the real stdin, which may be a terminal, an empty
// file or a pipe left open, depending on who runs them: by default it is
// empty, as if piped from an empty file. A test that needs more sets it.
func init() { stdin = strings.NewReader("") }

// useStdin makes text what kcodex exec finds on stdin for the rest of the
// test, as if piped in.
func useStdin(t *testing.T, text string) {
	t.Helper()
	saved := stdin
	stdin = strings.NewReader(text)
	t.Cleanup(func() { stdin = saved })
}

// TestReadPrompt: where the prompt comes from, as codex exec has it.
func TestReadPrompt(t *testing.T) {
	tests := []struct {
		name     string
		arg      string
		terminal bool   // stdin is a terminal
		in       string // else, what is piped in
		want     string
		err      error
		note     string
	}{
		{name: "argument", arg: "改了什么？", terminal: true, want: "改了什么？"},
		{name: "argument and pipe", arg: "改了什么？", in: "+go 1.25\n-go 1.21\n",
			want: "改了什么？\n\n<stdin>\n+go 1.25\n-go 1.21\n</stdin>", note: "Reading additional input from stdin...\n"},
		{name: "no newline at the end", arg: "改了什么？", in: "+go 1.25",
			want: "改了什么？\n\n<stdin>\n+go 1.25\n</stdin>", note: "Reading additional input from stdin...\n"},
		{name: "argument and an empty pipe", arg: "改了什么？", in: " \n", want: "改了什么？",
			note: "Reading additional input from stdin...\n"},
		{name: "dash", arg: "-", in: "管道里的问题\n", want: "管道里的问题\n"},
		{name: "dash and an empty pipe", arg: "-", in: "", err: errEmptyStdin},
		{name: "pipe alone", in: "管道里的问题\n", want: "管道里的问题\n", note: "Reading prompt from stdin...\n"},
		{name: "byte order mark", in: "\xef\xbb\xbf管道里的问题", want: "管道里的问题", note: "Reading prompt from stdin...\n"},
		{name: "not UTF-8", in: "\xff\xfe\x2d\x4e", err: errNotUTF8, note: "Reading prompt from stdin...\n"},
		{name: "terminal alone", terminal: true, err: errNoPrompt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTerminal(t, tt.terminal)
			var note bytes.Buffer
			got, err := readPrompt(tt.arg, strings.NewReader(tt.in), &note)
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Errorf("readPrompt = %q, %v; want %q, %v", got, err, tt.want, tt.err)
			}
			if note.String() != tt.note {
				t.Errorf("note = %q, want %q", note.String(), tt.note)
			}
		})
	}
}

// TestExecPipedPrompt: what is piped in reaches the model below the
// question, in one user message, as in Codex's
// exec_appends_piped_stdin_to_prompt_argument.
func TestExecPipedPrompt(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("把 Go 从 1.21 升到了 1.25。"))
	useModel(t, m)
	useStdin(t, "-go 1.21\n+go 1.25\n")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "这个改动做了什么？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	input := m.Prompts()[0].Input
	if got, want := input[len(input)-1].Content[0].Text, "这个改动做了什么？\n\n<stdin>\n-go 1.21\n+go 1.25\n</stdin>"; got != want {
		t.Errorf("user message = %q, want %q", got, want)
	}
	if got, want := stdout.String(), "把 Go 从 1.21 升到了 1.25。\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}
