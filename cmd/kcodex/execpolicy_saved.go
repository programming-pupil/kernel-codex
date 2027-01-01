package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/internal/columns"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// Lesson 116: what the user said yes to from now on, in one place, and how to take it back. It
// goes by the words of the rule, and not by a number: what one reads in a list may be another one
// by the time they type it.

// savedRules are the rules of the project here. ok is false if that is all there is to do: code is
// what to exit with.
func savedRules(stderr io.Writer) (said config.CommandRules, code int, ok bool) {
	stack, _, err := loadConfig(configFlags{}, stderr)
	if err == nil {
		said, err = commandRules(stack, stderr)
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return said, 1, false
	}
	if said.Saved == nil {
		fmt.Fprintln(stderr, "kcodex: the config says that this project is untrusted: nothing that you say yes to here is kept, and nothing that was is gone by")
		return said, 1, false
	}
	return said, 0, true
}

// runExecPolicyList lists them: what was said yes to, when, and, below it, the rules that somebody
// wrote, for of all that are about a command the strictest counts.
func runExecPolicyList(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprint(stderr, execPolicyUsage)
		return 2
	}
	said, code, ok := savedRules(stderr)
	if !ok {
		return code
	}
	cwd, _ := os.Getwd() // "": the whole path
	kept, err := remember.List(said.Saved.Path())
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	hint := ""
	if len(kept) == 0 {
		fmt.Fprintln(stdout, "you said yes from now on to nothing in this project")
	} else {
		fmt.Fprintf(stdout, "in this project you said yes from now on to what begins with\n")
		var rows [][]string
		for _, k := range kept {
			note := strings.TrimPrefix(k.Note, "yes from now on: ")
			if note == "" {
				note = "by hand"
				if k.Decision != execpolicy.Allow { // Lesson 117
					note += ": " + noSay(k.Decision)
				} else if !remember.Known.Whole(k.Rule) {
					note += ", and does not let all of that run: put it in default.rules, in the folder above"
				}
			}
			rows = append(rows, []string{veiled(k.String()), note})
		}
		printRows(stdout, rows)
		fmt.Fprintln(stdout, "in", shortPath(said.Saved.Path(), cwd))
		hint = reviewHint(kept, reviewNow()) // Lesson 117
	}
	if hint != "" {
		defer fmt.Fprintln(stdout, "\n"+hint)
	}
	if len(said.Policy.Rules) == 0 {
		return 0
	}
	fmt.Fprintln(stdout, "\nthese somebody wrote, and only an editor takes them out")
	var rows [][]string
	for _, r := range said.Policy.Rules {
		rows = append(rows, []string{string(r.Decision), veiled(r.String()), shortPath(r.At(), cwd)})
	}
	printRows(stdout, rows)
	return 0
}

// veiled is text, of a command or of a rule, as it goes to the screen where somebody looks at many: on one line, and without
// what looks like a key in it. Where they are asked about one (exec_approve.go) they see all of it.
func veiled(text string) string { return inLine(remember.Veil(text)) }

// printRows prints rows, each column as wide as it has to be.
func printRows(w io.Writer, rows [][]string) {
	var wide []int
	for _, row := range rows {
		for i, s := range row {
			if i == len(wide) {
				wide = append(wide, 0)
			}
			wide[i] = max(wide[i], wideAs(s))
		}
	}
	for _, row := range rows {
		line := " "
		for i, s := range row {
			line += " " + s + strings.Repeat(" ", wide[i]-wideAs(s)+1)
		}
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
}

// wideAs is how many columns s has on a terminal.
func wideAs(s string) (n int) {
	for _, r := range s {
		n += columns.Of(r)
	}
	return n
}

// runExecPolicyRemove takes the rule for the words args out of what was said yes to here.
func runExecPolicyRemove(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 1 { // "make test": as it stands in a list
		if l := shellsplit.Split(args[0]); l.Rest == nil && len(l.Commands) == 1 {
			args = l.Commands[0].Args
		}
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(stderr, execPolicyUsage)
		return 2
	}
	said, code, ok := savedRules(stderr)
	if !ok {
		return code
	}
	cwd, _ := os.Getwd()
	line := remember.Line(args)
	gone, err := remember.Remove(said.Saved.Path(), args)
	switch {
	case errors.Is(err, remember.ErrNotKept):
		fmt.Fprintf(stderr, "kcodex: in this project you did not say yes from now on to what begins with %s\n", veiled(line))
		for _, r := range slices.Concat(said.Policy.Rules, said.Saved.Rules().Rules) {
			if r.Decision == execpolicy.Allow && touches(r.String(), execpolicy.Words(args)) {
				fmt.Fprintf(stderr, "  there is %s, in %s\n", veiled(r.String()), shortPath(r.At(), cwd))
			}
		}
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	fmt.Fprintf(stdout, "gone: %s, from %s. You are asked again; a session that is open goes by it until it ends.\n", veiled(line), shortPath(gone.File, cwd))
	if r := said.Policy.Allow(args); r != nil { // of those kept, one is for no other's words
		fmt.Fprintf(stdout, "But it runs without a question all the same, for there is %s, in %s\n", veiled(r.String()), shortPath(r.At(), cwd))
	}
	return 0
}

// touches says whether a rule for a is about some of what one for b is, or the other way round.
func touches(a, b string) bool {
	return strings.HasPrefix(a+" ", b+" ") || strings.HasPrefix(b+" ", a+" ")
}
