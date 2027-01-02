package main

import (
	"cmp"
	"flag"
	"fmt"
	"io"
	"slices"

	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 53: kcodex debug env shows what shell_environment_policy comes
// to, before a command finds out. Codex has no such command: there, one
// asks the model to run env, and its answer goes to the server.

const debugEnvUsage = `Usage: kcodex debug env [-p profile] [-c key=value]... [-strict-config]

The variables a command the model runs sees, and where each comes from;
then those of this shell it does not see, and why: what
[shell_environment_policy] comes to. Names only, no value: some are keys.
Nothing runs, nothing is sent.
`

// runDebugEnv shows the environment of a command run where kcodex is.
func runDebugEnv(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug env", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugEnvUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprint(stderr, debugEnvUsage)
		return 2
	}
	_, cfg, err := loadConfig(c, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	ac := agentConfig(cfg)
	printEnv(stdout, ac.CommandEnv)
	if ac.Shell.Kind != usershell.Sh && !ac.NoLoginShell { // Lesson 54
		fmt.Fprintf(stdout, "the startup files of %s may set more, or others\n", ac.Shell.Path)
	}
	return 0
}

// printEnv lists the variables of a command the model runs with env, by
// name, and never a value.
func printEnv(w io.Writer, env kc.CommandEnv) {
	// The ids stand for those a session and a call have.
	c := unifiedexec.Command{Env: env, ThreadID: "session", CallID: "call", Permissions: "permissions"}
	var seen, hidden []shellenv.Var
	width := 0
	for _, v := range c.Environment() {
		width = max(width, len(v.Name))
		if v.Dropped == "" {
			seen = append(seen, v)
		} else {
			hidden = append(hidden, v)
		}
	}
	list := func(title string, vars []shellenv.Var, why func(shellenv.Var) string) {
		fmt.Fprintf(w, "%s: %d\n", title, len(vars))
		slices.SortFunc(vars, func(a, b shellenv.Var) int { return cmp.Compare(a.Name, b.Name) })
		for _, v := range vars {
			fmt.Fprintf(w, "    %-*s  %s\n", width, v.Name, why(v))
		}
	}
	list("a command the model runs sees", seen, func(v shellenv.Var) string { return v.From.String() })
	list("it does not see", hidden, func(v shellenv.Var) string { return v.Dropped })
	fmt.Fprintf(w, "one that runs in a sandbox sees %s too, and %s if it has no network\n", shellenv.Sandbox, shellenv.NoNetwork) // Lesson 120
	fmt.Fprintf(w, "a command you run (!) sees the same, but for what kcodex sets, %s and %s\n", shellenv.PermissionProfile, shellenv.ToolCallID)
}
