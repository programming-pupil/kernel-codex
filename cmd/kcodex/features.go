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
//
// Lesson 21: kcodex features enable NAME and disable NAME turn a feature
// on and off in config.toml, in place, as codex features enable and
// disable do (cli/src/main.rs): in config.toml only, never a profile's,
// for Codex refuses --profile there too. Turning on a feature under
// development warns, as there. kcodex writes through config.Stack.Write,
// whose checks Codex's command does not make: a feature the requirements
// pin is not turned the other way. Codex writes it, and every load puts
// the pinned value in force all the same.

const featuresUsage = `Usage: kcodex features list [-p profile] [-c key=value]... [-enable NAME]... [-disable NAME]... [-strict-config]
       kcodex features enable NAME
       kcodex features disable NAME

List the feature flags, by name: how far along each one is, and whether it
is on, with the config of the working directory. Turn one on or off in the
[features] table of a config file, or for one run with -enable, -disable.
enable and disable turn one on and off in config.toml in the kcodex home.
`

// runFeatures runs "kcodex features …".
func runFeatures(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "enable" || args[0] == "disable") {
		return runFeatureSet(args[0] == "enable", args[1:], stdout, stderr)
	}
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

// runFeatureSet runs "kcodex features enable NAME", or with on false,
// "kcodex features disable NAME".
func runFeatureSet(on bool, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, featuresUsage)
		return 2
	}
	name := args[0]
	spec, ok := features.All.Lookup(name)
	if !ok {
		fmt.Fprintf(stderr, "kcodex: unknown feature flag: %s (kcodex features list shows them)\n", name)
		return 2
	}
	stack, err := loadStack(configFlags{}) // no -p: config.toml
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	w, err := stack.Write("", featureEdit(features.All, name, on))
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	for _, warning := range w.Warnings {
		fmt.Fprintln(stderr, "kcodex: warning:", warning)
	}
	did := "Disabled"
	if on {
		did = "Enabled"
	}
	fmt.Fprintf(stdout, "%s feature %s in %s.\n", did, name, w.File)
	if on && spec.Stage == features.UnderDevelopment {
		fmt.Fprintf(stderr, "kcodex: warning: under-development features enabled: %s. They are incomplete "+
			"and may behave unpredictably. To stop this warning, set suppress_unstable_features_warning = true in %s.\n",
			name, w.File)
	}
	return 0
}

// featureEdit is the edit that turns the feature key of reg on or off.
// Turning off a feature that is off by default removes its key: a false
// written would keep it off even once a later version turns it on by
// default, though the user only meant "as it is". Codex's
// set_feature_enabled (core/src/config/edit.rs).
func featureEdit(reg features.Registry, key string, on bool) config.Edit {
	path := []string{"features", key}
	if s, _ := reg.Lookup(key); !on && !s.Default {
		return config.Edit{Path: path}
	}
	return config.Edit{Path: path, Value: on}
}
