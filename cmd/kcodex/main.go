// Command kcodex is the command-line entry of kernel-codex, a Go
// re-implementation of OpenAI Codex. Like the `codex` binary, it is a
// multitool: each subcommand is a different way to drive the same engine.
// Lesson 0 wired up the entry point; lesson 1 adds `debug responses`, which
// calls the model once, and `debug capture`, which shows what a client sends;
// lesson 2 adds `debug call`, which walks through one function call;
// lesson 3 adds `debug chat`, a conversation of several turns; lesson 4
// puts the model behind an interface and adds `debug events`, which shows
// a reply as the stream of events the engine reads; lesson 6 adds
// `debug turn`, a whole turn of the agent loop; lesson 8 adds `exec`, the
// first command for people: a turn, its steps on stderr, the answer on
// stdout; lesson 9 puts the engine behind a session, two queues away from
// the commands, and adds `debug queue`, which shows what crosses them.
// Later lessons add more.
package main

import (
	"fmt"
	"io"
	"os"

	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/pluginhost"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "0.1.0-dev"

const usage = `kcodex - a coding agent in your terminal

Usage:
  kcodex exec PROMPT                run one turn: the steps on stderr, the answer on stdout
  kcodex sessions list              the sessions kept: search them, rename, archive, delete them
  kcodex execpolicy list            what runs without a question from now on, and other rules
  kcodex execpolicy remove          take back a yes from now on
  kcodex execpolicy check           what rules files say of a command
  kcodex limits                     what is left of the account's limits, and when they reset
  kcodex debug responses PROMPT     call the model once and show both sides
  kcodex debug call PROMPT          one function call: tools, results, call_id
  kcodex debug chat TURN...         a conversation: one history, sent in full
  kcodex debug events PROMPT        a reply, as the events the engine reads
  kcodex debug turn PROMPT          the agent loop: tools until the model is done
  kcodex debug queue PROMPT...      a session: submissions, replies, events and their ids
  kcodex debug capture              print the requests a client sends
  kcodex debug config               the config layers, and where each value comes from
  kcodex debug providers            where exec's requests may go, and with what key
  kcodex debug http [URL]...        how requests go out: the proxy, the certificates trusted
  kcodex config set KEY VALUE       change a setting in your config file, in place (unset, version too)
  kcodex features list              the feature flags: how far along each is, and whether it is on
  kcodex features enable NAME       turn a feature on in config.toml (disable turns it off)
  kcodex version                    print the version
  kcodex help                       print this help
`

func main() {
	if kc.ServeScripts(os.Args, os.Stdin, os.Stdout) { // Lesson 74
		return
	}
	if pluginhost.ServeKeeper(os.Args, os.Stdin) { // Lesson 75
		return
	}
	if isPatchName(os.Args[0]) { // Lesson 55
		os.Exit(runApplyPatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command line and returns the process exit code. It takes
// its arguments and output streams as parameters so tests can call it
// directly instead of starting a process.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "exec":
		return runExec(args[1:], stdout, stderr)
	case "debug":
		return runDebug(args[1:], stdout, stderr)
	case "config":
		return runConfig(args[1:], stdout, stderr)
	case "features":
		return runFeatures(args[1:], stdout, stderr)
	case "sessions":
		return runSessions(args[1:], stdout, stderr) // Lesson 44
	case "limits":
		return runLimits(args[1:], stdout, stderr) // Lesson 90
	case "execpolicy":
		return runExecPolicy(args[1:], stdout, stderr) // Lesson 115
	case "version", "--version", "-V":
		fmt.Fprintln(stdout, "kcodex", version)
		return 0
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "kcodex: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}
