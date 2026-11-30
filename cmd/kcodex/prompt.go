package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// stdin is where kcodex exec reads a prompt from, besides its arguments.
// Tests swap it.
var stdin io.Reader = os.Stdin

var (
	errNoPrompt    = errors.New("no prompt: give one as an argument, or pipe one into stdin")
	errEmptyStdin  = errors.New("no prompt on stdin: it was empty")
	errNotUTF8     = errors.New("stdin is not UTF-8 text")
	utf8ByteMarker = []byte("\xef\xbb\xbf")
)

// readPrompt works out the prompt of kcodex exec, the way codex exec does
// (resolve_root_prompt in exec/src/lib.rs):
//
//   - an argument is the prompt. If stdin is a pipe or a file as well,
//     what comes through it is added below, in a <stdin> block, so that
//     `git diff | kcodex exec "review this"` sends both. Nothing comes
//     through, nothing is added.
//   - "-" says the prompt is on stdin, all of it.
//   - no argument: stdin is the prompt, if it is a pipe or a file. On a
//     terminal there is nothing to read, and that is an error.
//
// Reading stdin waits until it ends. Before kcodex waits, it says so on
// note: a pipe that nobody closes would otherwise look like kcodex hanging
// (`< /dev/null` gives it an end).
func readPrompt(arg string, in io.Reader, note io.Writer) (string, error) {
	piped := !isTerminal(in)
	switch {
	case arg == "-":
		return readStdin(in)
	case arg != "":
		if !piped {
			return arg, nil
		}
		fmt.Fprintln(note, "Reading additional input from stdin...")
		text, err := readStdin(in)
		if errors.Is(err, errEmptyStdin) {
			return arg, nil
		}
		if err != nil {
			return "", err
		}
		return withStdin(arg, text), nil
	case piped:
		fmt.Fprintln(note, "Reading prompt from stdin...")
		return readStdin(in)
	}
	return "", errNoPrompt
}

// readStdin reads all of in as text. A byte order mark some editors put
// first is dropped; bytes that are not UTF-8 are refused, as the API would
// refuse them.
func readStdin(in io.Reader) (string, error) {
	data, err := io.ReadAll(in)
	if err != nil {
		return "", fmt.Errorf("read stdin: %w", err)
	}
	data = bytes.TrimPrefix(data, utf8ByteMarker)
	if !utf8.Valid(data) {
		return "", errNotUTF8
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", errEmptyStdin
	}
	return string(data), nil
}

// withStdin puts what came through stdin below the prompt, in a block the
// model can tell apart from the question (prompt_with_stdin_context in
// Codex).
func withStdin(prompt, text string) string {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return prompt + "\n\n<stdin>\n" + text + "</stdin>"
}
