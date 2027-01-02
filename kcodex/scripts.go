package kcodex

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/programming-pupil/kernel-codex/codemode"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 74: where the scripts of CodeMode run.

// scriptHostArg is what a program is started with that is to run a script,
// alone. ps shows it.
const scriptHostArg = "kcodex-script-host"

// servesScripts says that this program calls ServeScripts, so that it can be
// started for a script. Started without that, it would begin all over again,
// whatever it is it does.
var servesScripts atomic.Bool

// ServeScripts is what a program calls first thing in main, before it looks
// at its arguments, if its agents have CodeMode:
//
//	func main() {
//		if kcodex.ServeScripts(os.Args, os.Stdin, os.Stdout) {
//			return
//		}
//		…
//
// Each script then runs in a process of its own: this program, started once
// more. There ServeScripts runs the script, and returns true when it is over:
// main is to return at once, for that is what ends a script nothing else can
// end. A script that takes all the memory it can get, or finds a hole in its
// engine, ends its own process, and the model reads what of.
//
// In a program that was started as usual it does nothing but take note, and
// returns false. Without the call, scripts run in the program itself
// (Config.ScriptHost).
func ServeScripts(args []string, in io.Reader, out io.Writer) bool {
	if len(args) != 2 || args[1] != scriptHostArg {
		servesScripts.Store(true)
		return false
	}
	codemode.Serve(in, out)
	return true
}

// scriptHost is where the scripts of an agent with the tools reg run: in a
// process of the program path, or of this one if it can do that; nil: here.
// It starts one, so as to say now if that does not work. around is what goes around it (cage.Bare). What is wrong
// with that the user is to know, if the program is this one: it runs in there, or there is something wrong with kcodex.
func scriptHost(path string, reg *tools.Registry, around func(path string) []string) (h *codemode.Host, warning string, err error) {
	if !tools.WritesScripts(reg.Specs()) {
		return nil, "", nil
	}
	ours := path == ""
	if path == "" {
		if !servesScripts.Load() {
			return nil, "", nil
		}
		self, err := os.Executable()
		if err != nil {
			return nil, "", fmt.Errorf("where this program is: %w", err)
		}
		path = self
	}
	h = &codemode.Host{Path: path, Args: []string{scriptHostArg}, Around: around} // Lesson 120
	check := func() error {
		ctx, cancel := context.WithTimeoutCause(context.Background(), 10*time.Second, fmt.Errorf("it said nothing for 10s"))
		defer cancel()
		return h.Check(ctx)
	}
	if err = check(); err != nil { // somebody else's program may need more than ours to start, a library of its own, say
		held := err
		h.Around = nil
		if err = check(); err == nil && ours {
			warning = fmt.Sprintf("The process that the model's scripts run in does not start in its sandbox (%v), so it runs without. Scripts have no way to files or to the network in any case, but that is now all there is to hold them. Please report this.", held)
		}
	}
	return h, warning, err
}
