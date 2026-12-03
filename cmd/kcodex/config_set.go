package main

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/programming-pupil/kernel-codex/config"
)

// Lesson 21: kcodex config set, unset and version change the user's config
// file the way a settings screen does: in place, comments and all, through
// config.Stack.Write and its checks. Codex has no such command: its TUI,
// and the programs that drive its app-server, send config/value/write and
// config/batchWrite (a later lesson), which write the same way
// (config_manager_service.rs).

const configUsage = `Usage: kcodex config set [-p profile] [-expect VERSION] KEY VALUE
       kcodex config unset [-p profile] [-expect VERSION] KEY
       kcodex config version [-p profile]

Change a setting in your config file, as a settings screen does: in place,
the rest of the file as it was, comments too. The file is config.toml in
the kcodex home, or with -p the profile's. KEY is dotted, as in TOML:
projects."/src/app".trust_level. VALUE is TOML, or else a string, as with
-c.

With -expect, the file must be at VERSION, as kcodex config version printed
it: if someone changed the file since, nothing is written. A key the
admin's requirements set cannot be written.
`

// runConfig runs "kcodex config …".
func runConfig(args []string, stdout, stderr io.Writer) int {
	nargs := map[string]int{"set": 2, "unset": 1, "version": 0}
	if len(args) == 0 {
		fmt.Fprint(stderr, configUsage)
		return 2
	}
	sub := args[0]
	want, ok := nargs[sub]
	if !ok {
		fmt.Fprint(stderr, configUsage)
		return 2
	}
	fs := flag.NewFlagSet("config "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, configUsage) }
	var c configFlags
	fs.Var(&c.profile, "p", "write the profile `NAME`'s file: NAME.config.toml in the kcodex home")
	var expect string
	if sub != "version" {
		fs.StringVar(&expect, "expect", "", "write only if the file is at `VERSION`")
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != want {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	var edit config.Edit
	if sub != "version" {
		path, err := config.ParseKey(fs.Arg(0))
		if err != nil {
			fmt.Fprintln(stderr, "kcodex:", err)
			return 2
		}
		edit.Path = path
		if sub == "set" {
			edit.Value = config.ParseValue(fs.Arg(1))
		}
	}
	stack, err := loadStack(c)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	if sub == "version" {
		l := stack.UserLayer()
		fmt.Fprintln(stdout, l.Version(), l.Path)
		return 0
	}
	w, err := stack.Write(expect, edit)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		if errors.Is(err, config.ErrVersionConflict) {
			fmt.Fprintln(stderr, "kcodex: nothing was written. kcodex config version prints the version now.")
		}
		return 1
	}
	for _, warning := range w.Warnings {
		fmt.Fprintln(stderr, "kcodex: warning:", warning)
	}
	switch {
	case !w.Changed:
		fmt.Fprintf(stdout, "%s says so already\n", w.File)
	case sub == "set":
		fmt.Fprintf(stdout, "set %s in %s\n", edit, w.File)
	default:
		fmt.Fprintf(stdout, "removed %s from %s\n", config.KeyPath(edit.Path), w.File)
	}
	fmt.Fprintln(stdout, w.Version)
	return 0
}
