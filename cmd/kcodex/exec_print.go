package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
)

// execPrinter shows a turn to the person who ran kcodex exec, on stderr,
// from the events the engine reports. debug turn prints the same events
// for someone looking inside kcodex; this one prints what a user wants to
// follow. Codex's exec does the same with EventProcessorWithHumanOutput.
type execPrinter struct {
	w io.Writer
}

// header says what kcodex is about to do: where, with which model, and
// the prompt it got.
func (p *execPrinter) header(model, effort string, tools []codexapi.Tool, prompt string) {
	wd, _ := os.Getwd()
	var names []string
	for _, t := range tools {
		names = append(names, t.Name)
	}
	fmt.Fprintf(p.w, "kcodex %s\n--------\n", version)
	fmt.Fprintf(p.w, "workdir: %s\nmodel: %s\nreasoning effort: %s\ntools: %s\n", wd, model, effort, strings.Join(names, ", "))
	fmt.Fprintf(p.w, "--------\nuser\n%s\n", prompt)
}

// print is the engine's Notify.
func (p *execPrinter) print(ev engine.Event) {
	if ev, ok := ev.(engine.ReplyReceived); ok {
		for _, it := range ev.Reply.Output {
			if it.Type == "message" {
				fmt.Fprintf(p.w, "kcodex\n%s\n", messageText(it))
			}
		}
	}
}

// failed says why the turn stopped.
func (p *execPrinter) failed(err error) {
	fmt.Fprintln(p.w, "ERROR:", err)
}

// interrupted says the turn was stopped on purpose.
func (p *execPrinter) interrupted() {
	fmt.Fprintln(p.w, "turn interrupted")
}

// messageText is the text of a message from the model.
func messageText(it codexapi.Item) string {
	var b strings.Builder
	for _, c := range it.Content {
		if c.Type == "output_text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}
