package pluginhost

import (
	"os/exec"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// open starts p.
func open(p Plugin) (*process, error) {
	cmd := exec.Command(p.Command, p.Args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &process{
		in: in, out: out,
		exited: make(chan struct{}),
		memory: func() uint64 { n, _ := procgroup.Resident(cmd.Process.Pid); return n },
		stop: func(time.Duration) {
			_ = in.Close()
			_ = cmd.Process.Kill()
		},
		reap: func() (string, string) {
			if err := cmd.Wait(); err != nil {
				return err.Error(), ""
			}
			return "exit status 0", ""
		},
	}, nil
}
