package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/cage"
	"github.com/programming-pupil/kernel-codex/shellenv"
)

// Lesson 120: kcodex debug sandbox runs a command of the user's own as the model's would run, in the sandbox that the
// permissions come to here; and shows the rules that the system gets. codex sandbox does the first.

const debugSandboxUsage = `Usage: kcodex debug sandbox [-as look|agreed|whole] [-rules] [-f FILE] [-permission-profile NAME] [-p profile] [-c key=value]... [-strict-config] [--] [COMMAND [ARG]...]

Run COMMAND, one of your own, in the sandbox that the model's commands run in
here, by the permissions that hold (kcodex debug access), and say what it was
kept from. No model is asked, and nothing is sent. -as says in which:

  agreed  one that you said yes to, or a rule of yours, or -yolo: what nobody
          can agree to is shut ("deny", and what no line is about), and all
          else is as without a sandbox. Where there is no such line there is
          none.
  look    one that ran without a question because it only looks: it reads what
          the permissions let it, writes nothing, and has no network.
  whole   all that the permissions say, to the letter.

-rules prints what the system is told, each rule with what it is for.

A sandbox holds the command and what it starts. It does not hold what runs
already, outside of it, and does what the command asks: Docker, launchctl,
open, osascript. With -as agreed a command can ask them, for what you agree to
may need to; so read what you agree to.
`

// notHeld is said each time: who sees only what is shut takes the rest for shut, too.
const notHeld = "not held: what the command has a program do that runs already, outside of the sandbox (Docker, launchctl, open, osascript)"

func runDebugSandbox(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("debug sandbox", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, debugSandboxUsage) }
	var c configFlags
	c.add(fs)
	file := fs.String("f", "", "the file with the profile")
	as := fs.String("as", string(cage.Agreed), "which sandbox")
	rules := fs.Bool("rules", false, "print the rules")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	kind := cage.Kind(*as)
	switch kind {
	case cage.Look, cage.Agreed, cage.Whole:
	default:
		fmt.Fprintf(stderr, "kcodex: debug sandbox: -as %s: want look, agreed or whole\n", inLine(*as))
		return 2
	}
	if !*rules && fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	stack, cfg, err := loadConfig(c, stderr)
	var h *heldHere
	if err == nil {
		h, err = permissionsHere(stack, cfg, *file, nil, stderr)
	}
	if err != nil {
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	here := cage.Here()
	if here.Err != nil && (!*rules || !errors.Is(here.Err, cage.ErrNone)) { // the rules can be read anywhere
		fmt.Fprintln(stderr, "kcodex: no sandbox:", here.Err)
		return 1
	}
	plan := cage.Of(h.door, kind)
	if plan == nil {
		fmt.Fprintf(stderr, "kcodex: no sandbox: %s shuts nothing that nobody can agree to, so such a command runs in none\n", approval.Show(h.p.InForce()))
	}
	if plan != nil {
		plan.Terminal = true // that of whoever types this
	}
	if *rules && plan != nil {
		text, paths, err := plan.Rules(true)
		if err != nil {
			fmt.Fprintln(stderr, "kcodex: no sandbox:", err)
			return 1
		}
		fmt.Fprintln(stdout, text)
		for i, path := range paths {
			fmt.Fprintf(stdout, "; P%d is %s\n", i, approval.Show(path))
		}
		if kind == cage.Agreed {
			fmt.Fprintln(stdout, ";", notHeld)
		}
	}
	if fs.NArg() == 0 {
		return 0
	}
	return runCaged(fs.Args(), h, here, plan, stdin, stdout, stderr)
}

// runCaged runs args by plan, nil: by none, and says what they were kept from.
func runCaged(args []string, h *heldHere, here cage.System, plan *cage.Plan, stdin io.Reader, stdout, stderr io.Writer) int {
	prefix, more := []string(nil), []string(nil)
	if plan != nil {
		var err error
		if prefix, err = here.Args(plan); err != nil {
			fmt.Fprintln(stderr, "kcodex: no sandbox:", err)
			return 1
		}
		more = []string{shellenv.Sandbox + "=" + here.Name}
		if !plan.Network {
			more = append(more, shellenv.NoNetwork+"=1")
		}
		for _, s := range plan.Notes() {
			fmt.Fprintln(stderr, "kcodex:", s)
		}
	}
	all := append(prefix, args...)
	cmd := exec.Command(all[0], all[1:]...)
	said := &heard{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, io.MultiWriter(stdout, said), io.MultiWriter(stderr, said)
	cmd.Env = append(os.Environ(), more...)
	err := cmd.Run()
	if plan != nil {
		for _, s := range plan.Blocked(said.String(), h.at.Roots[0], err != nil, h.door).Tells(plan.Kind, strings.Join(args, " ")) {
			fmt.Fprintln(stderr, "kcodex:", s)
		}
		if plan.Kind == cage.Agreed {
			fmt.Fprintln(stderr, "kcodex:", notHeld)
		}
	}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return exit.ExitCode()
	case err != nil:
		fmt.Fprintln(stderr, "kcodex:", err)
		return 1
	}
	return 0
}

// heard is the end of what a command wrote, on both of its outputs.
type heard struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *heard) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	const most = 256 << 10
	if l.b.Len() > 2*most {
		l.b.Next(l.b.Len() - most)
	}
	return l.b.Write(p)
}

func (l *heard) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
