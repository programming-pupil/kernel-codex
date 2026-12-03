package main

import (
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
)

// Lesson 19: kcodex features list shows each feature flag, its stage, and
// whether it is on, with the config of the working directory: the same
// layers exec reads, -p, -c, -enable and -disable on top. codex features
// list prints the same three columns (cli/src/main.rs).
//
// Lesson 20: a feature the admin's requirements pin says so, and where
// the requirement comes from: no flag changes it.

const featuresUsage = `Usage: kcodex features list [-p profile] [-c key=value]... [-enable NAME]... [-disable NAME]... [-strict-config]

List the feature flags, by name: how far along each one is, and whether it
is on, with the config of the working directory. Turn one on or off in the
[features] table of a config file, or for one run with -enable, -disable.
`

// runFeatures runs "kcodex features …".
func runFeatures(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "list" {
		fmt.Fprint(stderr, featuresUsage)
		return 2
	}
	fs := flag.NewFlagSet("features list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, featuresUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	stack, vals, err := loadConfig(c, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	set := features.All.Resolve(vals.Features)
	specs := append(features.Registry(nil), features.All...)
	sort.Slice(specs, func(i, j int) bool { return specs[i].Key < specs[j].Key })
	keyWidth, stageWidth := 0, 0
	for _, s := range specs {
		keyWidth = max(keyWidth, len(s.Key))
		stageWidth = max(stageWidth, len(s.Stage.String()))
	}
	pins := stack.Requirements.Origins()
	for _, s := range specs {
		line := fmt.Sprintf("%-*s  %-*s  %-5t", keyWidth, s.Key, stageWidth, s.Stage, set.Enabled(s.Key))
		if l := pins[config.KeyPath([]string{"features", s.Key})]; l != nil {
			line += "  pinned by requirements, " + l.Name()
		}
		fmt.Fprintln(stdout, strings.TrimRight(line, " "))
	}
	return 0
}
