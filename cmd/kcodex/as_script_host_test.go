package main

import "os"

// Lesson 74: the processes kcodex starts for scripts are this test binary
// too, when kcodex is (TestMain). Nothing in their environment says so, for
// they get none: the argument does. The name of this file has it go first: the
// init of config_test.go wants to be in this directory, and they are not.
func init() {
	if len(os.Args) == 2 && os.Args[1] == "kcodex-script-host" {
		main()
		os.Exit(0)
	}
}
