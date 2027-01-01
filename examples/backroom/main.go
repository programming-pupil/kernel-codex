// Command backroom answers questions about the folder of a shop, with a table of what the
// model may read and write there. Lesson 118 adds it.
//
// The table is in a file, as kcodex debug access takes it, so what it comes to can be looked
// at before a model has it:
//
//	kcodex debug access -f shop.toml config/secrets.yaml docs/price.md
//
// What the table denies, no tool of kcodex's opens, whoever says yes. What it lets be read
// only, a patch may still change if the one at the keyboard agrees, and they are told which
// line it is that they say yes to. What a command like python x.py opens, nobody here sees:
// see kcodex.Config.Permissions.
//
//	export OPENAI_API_KEY=…
//	go run ./examples/backroom -dir shop -f shop.toml 'config 里都有什么？'
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/programming-pupil/kernel-codex/kcodex"
)

const instructions = "你替店里的人查文件、改文件，用工具看，不猜。回答简短。有什么没看到、没改成，照实说。"

func main() {
	name := flag.String("m", "gpt-6-luna", "model")
	dir := flag.String("dir", ".", "the shop's folder")
	file := flag.String("f", "", "the file with the table; without it nothing is held back")
	flag.Parse()
	key := os.Getenv("OPENAI_API_KEY")
	if key == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "backroom: OPENAI_API_KEY is not set, or there is no question")
		os.Exit(2)
	}
	cfg := kcodex.Config{APIKey: key, BaseURL: os.Getenv("OPENAI_BASE_URL"), ModelName: *name}
	err := permit(&cfg, *file)
	if err == nil {
		err = run(context.Background(), cfg, *dir, os.Stdin, os.Stdout, flag.Args())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "backroom:", err)
		os.Exit(1)
	}
}

// permit gives cfg the table in file.
func permit(cfg *kcodex.Config, file string) error {
	if file == "" {
		return nil
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var table map[string]any
	if err := toml.Unmarshal(b, &table); err != nil {
		return err
	}
	p, notes, err := kcodex.ReadProfile(strings.TrimSuffix(filepath.Base(file), ".toml"), table)
	if err != nil {
		return err // a table with a mistake in it is none: it would hold back less than it seems to
	}
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "backroom:", n)
	}
	home, _ := os.UserHomeDir()
	cfg.Permissions = &kcodex.Permissions{Profile: p, Home: home, Tmp: os.Getenv("TMPDIR")}
	return nil
}

// run is main without the environment, so a test can give it a fake model.
func run(ctx context.Context, cfg kcodex.Config, dir string, in io.Reader, out io.Writer, questions []string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	keys := bufio.NewReader(in)
	cfg.Instructions, cfg.Cwd = instructions, dir
	cfg.Tools = []kcodex.Tool{kcodex.ReadFile(root), kcodex.ListDir(root), kcodex.ViewImage(root), kcodex.ExecCommand(), kcodex.ApplyPatch()}
	cfg.Approve = func(_ context.Context, r kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
		fmt.Fprintf(out, "  ? %s\n", strings.ReplaceAll(strings.TrimSpace(r.Shown()), "\n", "\n    "))
		for _, p := range r.Parts {
			if p.Why != "" {
				fmt.Fprintln(out, "    asked because", p.Why)
			}
		}
		for _, v := range r.Beyond {
			fmt.Fprintln(out, "    !", v.Because())
		}
		for _, v := range r.Shut {
			fmt.Fprintln(out, "    !", v.Because())
		}
		fmt.Fprint(out, "    y or n: ")
		line, err := keys.ReadString('\n')
		if err != nil && line == "" {
			return kcodex.ApprovalAnswer{}, err
		}
		if strings.TrimSpace(line) == "y" {
			return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
		}
		return kcodex.ApprovalAnswer{Decision: kcodex.Denied}, nil
	}
	agent, err := kcodex.New(cfg)
	if err != nil {
		return err
	}
	s := agent.Start(ctx)
	defer s.Close()
	for _, q := range questions {
		fmt.Fprintln(out, "you:", q)
		res, err := s.Run(ctx, q, func(ev kcodex.Event) {
			switch ev := ev.(type) {
			case kcodex.ToolStarted:
				fmt.Fprintln(out, "  →", ev.Call.Name, asked(ev.Call.Arguments))
			case kcodex.ToolDone:
				fmt.Fprintln(out, "  ←", short(ev.Output))
			case kcodex.ToolRefused:
				fmt.Fprintln(out, "  ×", ev.Call.Name, asked(ev.Call.Arguments))
				fmt.Fprintln(out, "  ←", short(ev.Output))
			}
		})
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "it:", res.LastMessage)
	}
	return nil
}

// asked is what a call is about: the path, or the command.
func asked(arguments string) string {
	var a struct{ Path, Cmd, Input string }
	_ = json.Unmarshal([]byte(arguments), &a) // what is no JSON the model hears of
	return short(a.Path + a.Cmd + a.Input)
}

// short is the last of a few lines of text, on one line: of a command that is what it printed.
func short(text string) string {
	if _, out, ok := strings.Cut(text, "\nOutput:\n"); ok {
		text = out
	}
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 220 {
		text = string(r[:220]) + "…"
	}
	return text
}
