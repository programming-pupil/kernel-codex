package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
)

// Lesson 115: the rules for commands, as the user gets to see them.

// commandRules reads the rules of all who may write some. What they say that kcodex does not
// go by is said on stderr.
func commandRules(stack *config.Stack, stderr io.Writer) (config.CommandRules, error) {
	said, err := stack.CommandRules()
	if err != nil {
		return said, err
	}
	for _, note := range said.Policy.Ignored {
		fmt.Fprintln(stderr, "kcodex: warning:", note)
	}
	return said, nil
}

// rulesHeader says for the header where the rules for commands are from, and how many there
// are: one that somebody else wrote may allow what the user would not. "": there are none.
func rulesHeader(said config.CommandRules, cwd string) string {
	var all []string
	for _, f := range said.From {
		where := shortPath(f.Path, cwd)
		switch {
		case f.Disabled != "":
			where += " left out (the project is not trusted)" // what to do about it, a warning says
		case f.Rules == 1:
			where = "1 in " + where
		default:
			where = fmt.Sprintf("%d in %s", f.Rules, where)
		}
		all = append(all, where)
	}
	return strings.Join(all, ", ")
}

// shortPath is path as somebody in cwd would write it.
func shortPath(path, cwd string) string {
	if cwd, err := filepath.Abs(cwd); err == nil {
		if rel, err := filepath.Rel(cwd, path); err == nil && filepath.IsLocal(rel) {
			return inLine(rel)
		}
	}
	home, err := os.UserHomeDir()
	if real, err := filepath.EvalSymlinks(home); err == nil { // so is path, if it is the user's
		home = real
	}
	if rel, no := filepath.Rel(home, path); err == nil && no == nil && filepath.IsLocal(rel) {
		return inLine(filepath.Join("~", rel))
	}
	return inLine(path)
}
