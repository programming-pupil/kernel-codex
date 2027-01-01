package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/config"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/features"
	"github.com/programming-pupil/kernel-codex/provenance"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/session"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 111: kcodex debug asked says which commands the user would be asked about, and
// for what in them, before a model writes one. Codex has the like for its rules (codex
// execpolicy check).

const debugAskedUsage = `Usage: kcodex debug asked [-f FILE] [-p profile] [-c key=value]... [-strict-config] [-resume SESSION] COMMAND...

Whether the user is asked before the model's command COMMAND runs here, one
argument each, and why: which of the commands it is made of is not known to
only look, and which of your rules it is because of. It goes by your shell's
startup files and by the files that are here, as exec does. COMMAND does not
run, and nothing is sent. It exits with 3 if you are asked about one, with 4 if a
rule forbids one.

-resume SESSION: as if the model wrote it next in that session. What in it the
user never said there is said too, and what the model had read it in. Where
nothing is said of that, nothing was found: the model may have put in words of
its own what it read.
`

// runDebugAsked judges the commands in args. It exits with 0 if none is asked about, with 3
// if one is, and with 4 if one does not run, for a rule forbids it, or the permissions.
func runDebugAsked(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug asked", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugAskedUsage) }
	var c configFlags
	c.add(fs)
	file := fs.String("f", "", "the file with the profile")
	resume := fs.String("resume", "", "the session, by ID or name, that the command is as if written in")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 {
		fmt.Fprint(stderr, debugAskedUsage)
		return 2
	}
	stack, cfg, err := loadConfig(c, stderr)
	var dir, home string
	if err == nil {
		dir, err = os.Getwd()
	}
	if err == nil {
		home, err = config.Home(os.Getenv("KCODEX_HOME"))
	}
	held := access.Default() // Lesson 118
	if err == nil && *file != "" {
		var notes []string
		held, notes, err = profileIn(*file)
		for _, n := range notes {
			fmt.Fprintln(stderr, "kcodex: warning:", n)
		}
	}
	var d *door.Door
	if err == nil {
		d, err = permissionsOf(held, cfg).At(dir, filepath.Join(home, spill.SubDir))
	}
	var said []codexapi.Item // Lesson 114
	if err == nil && *resume != "" {
		var src *forkSource
		if src, err = findToLookAt("debug asked", *resume); err == nil {
			said = session.EverSaid(src.saved)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	rules, err := commandRules(stack, stderr) // Lesson 115
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	ac, on := agentConfig(cfg), features.All.Resolve(knownFeatures(cfg.Features))
	turn := tools.Turn{Cwd: dir, Terminals: unifiedexec.NewManager(), Env: ac.CommandEnv, Shell: usershell.Commands{User: ac.Shell, NoLogin: ac.NoLoginShell}, Rules: rules.Policy, Home: home, Door: d}
	if on.Enabled(features.ReadOnlyCommands) {
		turn.Looks = readonly.Known
	}
	if on.Enabled(features.ShellSnapshot) {
		turn.Shell.Snapshots = usershell.NewSnapshots(usershell.SnapshotOptions{Shell: ac.Shell, Dir: filepath.Join(home, usershell.SubDir), ID: "debug-asked", Env: ac.CommandEnv,
			Report: func(err error) { fmt.Fprintln(stderr, "kcodex: warning:", err) }})
		turn.Shell.Snapshots.Prepare(dir)
		defer turn.Shell.Snapshots.Close()
	}
	if rules.Saved != nil { // Lesson 116
		turn.Kept, turn.Keeps = rules.Saved.Rules, remember.Known
	}
	from := provenance.Where{Folders: []string{filepath.Join(home, spill.SubDir)}}
	if said != nil {
		c := stack.AgentsMD(cfg, home)
		rules, _ := agentsmd.NewReader(c).Read(dir)
		from.Own, from.Trusted = rules.Own, c.Trusted(dir)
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
		switch r.Need {
		case approval.Free:
			fmt.Fprintln(stdout, "runs without asking"+besides(r.With))
			p.rulesSay(r, true)
			continue
		case approval.Forbidden:
			code = 4
			fmt.Fprintln(stdout, "does not run, and you are not asked")
			p.rulesSay(r, true)
			p.shut(r)
			continue
		}
		code = max(code, 3)
		fmt.Fprintln(stdout, "you are asked")
		p.rulesSay(r, true)
		r.Origins = provenance.Find(said, r, from)
		p.origins(r, true)
		p.parts(r, true)
		p.shut(r)
		p.owns(r)
		if r.Need == approval.Must && len(r.Origins) == 0 {
			p.keeps(r)
		}
	}
	return code
}
