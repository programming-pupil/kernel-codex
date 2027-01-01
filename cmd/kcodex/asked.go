package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 111: kcodex debug asked says which commands the user would be asked about, and
// for what in them, before a model writes one. Codex has the like for its rules (codex
// execpolicy check).

const debugAskedUsage = `Usage: kcodex debug asked [-p profile] [-c key=value]... [-strict-config] COMMAND...

Whether the user is asked before the model's command COMMAND runs here, one
argument each, and why: which of the commands it is made of is not known to
only look. It goes by your shell's startup files and by the files that are
here, as exec does. COMMAND does not run, and nothing is sent.
`

// runDebugAsked judges the commands in args. It exits with 0 if none is asked about, and
// with 3 if one is.
func runDebugAsked(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug asked", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugAskedUsage) }
	var c configFlags
	c.add(fs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprint(stderr, debugAskedUsage)
		return 2
	}
	_, cfg, err := loadConfig(c, stderr)
	var dir, home string
	if err == nil {
		dir, err = os.Getwd()
	}
	if err == nil {
		home, err = config.Home(os.Getenv("KCODEX_HOME"))
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	ac, on := agentConfig(cfg), features.All.Resolve(knownFeatures(cfg.Features))
	turn := tools.Turn{Cwd: dir, Terminals: unifiedexec.NewManager(), Env: ac.CommandEnv, Shell: usershell.Commands{User: ac.Shell, NoLogin: ac.NoLoginShell}}
	if on.Enabled(features.ReadOnlyCommands) {
		turn.Looks = readonly.Known
	}
	if on.Enabled(features.ShellSnapshot) {
		turn.Shell.Snapshots = usershell.NewSnapshots(usershell.SnapshotOptions{Shell: ac.Shell, Dir: filepath.Join(home, usershell.SubDir), ID: "debug-asked", Env: ac.CommandEnv,
			Report: func(err error) { fmt.Fprintln(stderr, "kcodex: warning:", err) }})
		turn.Shell.Snapshots.Prepare(dir)
		defer turn.Shell.Snapshots.Close()
	}
	exec := tools.MustRegistry(tools.ExecCommand())
	code, p := 0, &execPrinter{w: stdout}
	for i, line := range fs.Args() {
		arguments, _ := json.Marshal(map[string]string{"cmd": line}) // a string: it cannot fail
		r := exec.Approval(tools.WithTurn(context.Background(), turn), codexapi.Item{Type: "function_call", Name: "exec_command", CallID: "call", Arguments: string(arguments)})
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		p.boxed(approval.Show(line), 0, false)
		if r.Need == approval.Free {
			fmt.Fprintln(stdout, "runs without asking"+besides(r.With))
			continue
		}
		code = 3
		fmt.Fprintln(stdout, "you are asked")
		p.parts(r.Parts, r.Dir, true)
	}
	return code
}
