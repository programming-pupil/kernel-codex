package main

import (
	"os"

	"github.com/programming-pupil/kernel-codex/pluginhost"
)

// Lesson 75: the keeper of kcodex's plugins is this test binary too, as the
// processes of scripts are (as_script_host_test.go).
func init() {
	if pluginhost.ServeKeeper(os.Args, os.Stdin) {
		os.Exit(0)
	}
}
