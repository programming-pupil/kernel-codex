// Command editor is an editor with a model beside it, as small as it can be:
// it opens files, shows nothing of them, and takes what you say to the model.
// Lesson 82 adds it.
//
// Said beside an editor, "this file" is the open one, and only the editor
// knows which that is. So with each message it brings the file and the lines
// that are selected (kcodex.InputContext). It need not remember what it said
// before: kcodex tells the model what is new, and that a file is closed.
//
// It says three things, in three voices:
//
//   - which file is open, and what is selected: somebody wrote that, and not
//     the editor. It does not vouch for it;
//   - how wide the panel is that the answer is read in: its own words, about
//     itself. Trusted;
//   - that the user does the editing here: a rule for the whole session
//     (kcodex.AgentsMD.Session), between the user's own and the project's.
//
// There is nothing else to it: run it in a project and type
//
//	:open main.go 10-20
//	what does this do?
//	:close
//
//	export OPENAI_API_KEY=…
//	go run ./examples/editor
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const (
	instructions = "你在一个编辑器旁边，帮用户看代码、想怎么改。用 read_file 和 list_dir 看项目里的文件。"
	rule         = "用户自己动手改文件：告诉他改哪一行、改成什么，不要说你已经改了。"
	panel        = "The user reads your answer in a side panel 40 columns wide: short lines, no tables."
)

// editor is what is on the screen: the open file, and the lines selected in it,
// from and to counted from 1; 0: none.
type editor struct {
	root     *os.Root
	file     string
	from, to int
}

// open is ":open file" or ":open file from-to".
func (e *editor) open(args string) error {
	name, lines, _ := strings.Cut(strings.TrimSpace(args), " ")
	if _, err := e.root.Stat(name); err != nil {
		return err
	}
	from, to := 0, 0
	if lines != "" {
		if _, err := fmt.Sscanf(lines, "%d-%d", &from, &to); err != nil || from < 1 || to < from {
			return fmt.Errorf("%q: want lines as 10-20", lines)
		}
	}
	e.file, e.from, e.to = name, from, to
	return nil
}

// selected are the lines selected, "" for none, as they are in the file now.
func (e *editor) selected() string {
	if e.from == 0 {
		return ""
	}
	b, err := e.root.ReadFile(e.file)
	if err != nil {
		return ""
	}
	lines := strings.SplitAfter(string(b), "\n")
	return strings.Join(lines[min(e.from-1, len(lines)):min(e.to, len(lines))], "")
}

// says is what the user says, with what is on the screen as they say it. An
// empty Text says that there is none: no file open, nothing selected.
func (e *editor) says(words string) kcodex.Input {
	return kcodex.Input{
		kcodex.InputContext(kcodex.Context{Key: "open_file", Text: e.file}),
		kcodex.InputContext(kcodex.Context{Key: "selection", Text: e.selected()}),
		kcodex.InputContext(kcodex.Context{Key: "panel", Text: panel, Trusted: true}),
		kcodex.InputText(words),
	}
}

func main() {
	name := flag.String("m", "gpt-6-luna", "model")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "editor: OPENAI_API_KEY is not set")
		os.Exit(2)
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name}
	os.Exit(run(context.Background(), cfg, os.Stdin, os.Stdout))
}

// run is main without the environment, so a test can give it a fake model. The
// project is the directory it runs in.
func run(ctx context.Context, cfg kcodex.Config, in io.Reader, out io.Writer) int {
	root, err := os.OpenRoot(".")
	if err != nil {
		fmt.Fprintln(out, "editor:", err)
		return 1
	}
	defer root.Close()
	cfg.Instructions, cfg.Tools = instructions, []kcodex.Tool{kcodex.ReadFile(root), kcodex.ListDir(root)}
	cfg.AgentsMD = &kcodex.AgentsMD{Session: rule}
	agent, err := kcodex.New(cfg)
	if err != nil {
		fmt.Fprintln(out, "editor:", err)
		return 1
	}
	s := agent.Start(ctx)
	defer s.Close()
	e := &editor{root: root}
	for lines := bufio.NewScanner(in); lines.Scan(); {
		line := strings.TrimSpace(lines.Text())
		args, opens := strings.CutPrefix(line, ":open ")
		switch {
		case line == "":
		case opens:
			if err := e.open(args); err != nil {
				fmt.Fprintln(out, "editor:", err)
			}
		case line == ":close":
			*e = editor{root: root}
		default:
			res, err := s.RunInput(ctx, e.says(line), kcodex.SettingsUpdate{}, nil)
			if err != nil {
				fmt.Fprintln(out, "editor:", err)
				return 1
			}
			fmt.Fprintf(out, "%s\n\n", res.LastMessage)
		}
	}
	return 0
}
