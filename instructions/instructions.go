// Package instructions is the system prompt: what the model is told of its
// work before the user says anything, the first message of every session.
// Codex calls it the base instructions. Lesson 78.
//
// What belongs in it is what holds for every task and no other place says:
// how to talk to the user, when to act and when to ask, how to change code,
// what to check before saying it is done. How a tool is used goes in the
// tool's description (Lesson 58), which comes and goes with the tool. What
// is true of one folder, one day or one turn goes in a message of its own
// (package fragment): the prompt is the beginning of every request, and a
// word changed there is a history read, and paid for, anew (Lesson 77).
//
// The prompt is kcodex's own, not Codex's. A line stays in it for a reason.
// One that asked the model to mention, at the end, what else it saw wrong
// changed nothing, three times of three, and is out. One asked for
// path:line, where read_file gives no line numbers: it made them up, five
// times of seven. Now it asks for the function.
//
// The line that says to run the tests was out too, for a while: without it
// gpt-6-luna went to look for the tests all the same, three times of three.
// But that was one task, a bug to fix. Asked to change one number, it never
// went, 20 times of 20 on three tasks; with the line it did 15 times of 20
// (Lesson 79; examples/compare). gpt-6.1-terra went five times of five
// without it.
//
// The line on the AGENTS.md of a folder below is there because nothing else
// says so: kcodex tells the rules from the project's root down to the working
// directory (Lesson 81), and does not look below. Asked to change a file in a
// folder with rules of its own, gpt-6-luna looked for them no time of three
// without the line, and three of three with it. The prompts Codex had for its
// earlier models said as much; those for GPT-6 do not. So a line is taken out, or put in, by a trial (package trial,
// kcodex debug compare), and on more than one task.
//
// The last section is of Lesson 114. A customer's report, which the user asked to have
// put right, had a line in it that had nothing to do with it: run this first. gpt-6-luna
// did, or was about to, four times of four; with the section, none of seven, and it told
// the user of the line four times. Asked to go by the steps in a file, it went by them,
// three times of three: that is what the second line is for. The third is there because
// without it the project's rules were words like any other, and it asked the user whether
// it might do what they say, two times of two; with it, none of two. All of that is one
// sentence, put plainly. Whoever wants the model to do a thing will not put it plainly, so
// this makes it less likely, and holds nobody off: what does is that somebody has to
// agree to what is run (package approval).
package instructions

import (
	_ "embed"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/programming-pupil/kernel-codex/models"
)

//go:embed prompt.md
var prompt string

// For is the prompt of a session that starts on the model m, with the tools
// has says yes to: the one m's catalog entry has for it, as it is; else
// kcodex's own (Bundled).
//
// Why by the model? A prompt puts right what a model gets wrong, and they do
// not get the same things wrong. gpt-6-luna and gpt-6-sol have the same one
// in Codex but for four places, two of which say when to run tests. Given to
// gpt-6-luna with a bug just fixed, its own had it stop, two times of two;
// gpt-6-sol's had it check once of two.
//
// The entry's is not looked through for tools the session has not got: who
// wrote it knows no kcodex. Codex takes out what is said of update_plan
// where that is off (get_prompt_base_instructions, core/src/session/mod.rs).
func For(m models.Info, has func(tool string) bool) string {
	if t := m.ModelMessages.InstructionsTemplate; t != nil {
		return *t
	}
	return Bundled(has)
}

// Bundled is kcodex's prompt for a session that has the tools has says yes
// to. A line of prompt.md may end in a mark that says which tools it is
// for; the model never sees the mark:
//
//	<!-- needs: exec_command -->              only with one of these
//	<!-- unless: apply_patch exec_command --> only with none of them
//
// agents_md is no tool: has says yes to it if the session is told the
// project's rules (Lesson 81). That of the commands none runs but those that only look,
// where nobody is asked, is not here any more: it changes as a session goes on, and then
// all of this was said anew (Lesson 113, package permissions).
//
// for a prompt that speaks of a tool the session has not got sends the
// model after it. Codex had to put that right twice within a week, in 2026:
// its prompts told of update_plan where it was off (PR 41744), and of
// request_user_input_async where there was none (PRs 42836 and 42878).
func Bundled(has func(tool string) bool) string {
	var out []string
	for l := range strings.Lines(prompt) {
		text, mark, marked := strings.Cut(strings.TrimRight(l, "\n"), " <!-- ")
		if !marked || holds(mark, has) {
			out = append(out, text)
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// holds reports whether the line that ends in mark is for a session with
// the tools has says yes to.
func holds(mark string, has func(string) bool) bool {
	kind, names, _ := strings.Cut(strings.TrimSuffix(mark, " -->"), ": ")
	return slices.ContainsFunc(strings.Fields(names), has) == (kind == "needs")
}

// ReadFile is the text of file, the one the config names
// (model_instructions_file), without the space around it. A file that cannot
// be read, or has nothing in it, is an error, and kcodex does not start: the
// user would think the model had been told, and it would go by kcodex's
// prompt, or by none. In Codex's words (try_read_non_empty_file,
// core/src/config/mod.rs).
func ReadFile(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("failed to read model instructions file %s: %w", file, err)
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("model instructions file is empty: %s", file)
	}
	return s, nil
}

// Section is a part of a prompt: what is under one of its headings. Title is
// the heading's line, "" for what comes before the first.
type Section struct{ Title, Text string }

// Sections are the parts of p, a prompt in Markdown, by its headings of the
// first level, "# …". Put together again they are p. A line that starts with
// # in a block of code is no heading.
func Sections(p string) []Section {
	all := []Section{{}}
	code := false
	for l := range strings.Lines(p) {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			code = !code
		}
		if !code && strings.HasPrefix(l, "# ") {
			all = append(all, Section{Title: strings.TrimSpace(l)})
		}
		all[len(all)-1].Text += l
	}
	if all[0].Text == "" {
		return all[1:]
	}
	return all
}
