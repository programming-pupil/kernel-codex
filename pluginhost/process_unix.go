//go:build darwin || linux

package pluginhost

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// open starts p, in a session of its own: away from the terminal, so that a
// Ctrl-C there is not for it, and in a process group with all it will start.
func open(p Plugin, grace time.Duration, k *keeper) (*process, error) {
	cmd := exec.Command(p.Command, p.Args...)
	cmd.Env = environment(cmd.Environ())
	cmd.Dir = "/" // so as to hold on to no directory; the state says where the session is
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	last := &tail{most: 4 << 10}
	cmd.Stderr = last
	cmd.WaitDelay = drain // for the end of stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	onlyThree()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	if err := k.watch(pid); err != nil {
		_ = procgroup.End(cmd.Process, 0)
		_ = cmd.Wait()
		return nil, fmt.Errorf("nobody would end it if this program could not: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = procgroup.Exited(cmd.Process)
		close(exited)
	}()
	var left error // that cannot be killed
	return &process{
		in: in, out: out, exited: exited,
		memory: func() uint64 { return procgroup.Memory(pid) },
		stop: func(wait time.Duration) {
			_ = in.Close() // that says it, to a plugin that keeps the rules
			select {
			case <-exited:
			case <-time.After(wait):
			}
			// The first process may be gone, and the rest are not. It has not
			// been waited for: until reap does, the group is nobody else's.
			left = procgroup.End(cmd.Process, grace)
		},
		reap: func() (how, said string) {
			select {
			case <-exited:
				k.forget(pid)
				_ = cmd.Wait()
				how = cmd.ProcessState.String()
			case <-time.After(time.Second): // stuck in the kernel
				go func() { _ = cmd.Wait() }()
				how = "it does not end"
			}
			if left != nil {
				how += ", " + left.Error()
			}
			return how, last.line()
		},
	}, nil
}

// onlyThree sees to it that what is started from now on gets its three
// streams, and nothing else that is open here. Go says so of every file it
// opens; but one that this program was started with, by a shell's 5<secrets
// or a parent that was careless, would go to every child.
var onlyThree = sync.OnceFunc(func() {
	files, _ := os.ReadDir("/dev/fd")
	for _, f := range files {
		if fd, err := strconv.Atoi(f.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
})

// environment is what a plugin gets of env: what any program needs to find
// its way. The keys in there are none of its business. The names are those
// Codex hands to the MCP servers it starts (DEFAULT_ENV_VARS in
// rmcp-client/src/utils.rs), but one that only macOS has, and all of LC_
// rather than LC_ALL. To hand a plugin more, its command can be /usr/bin/env.
func environment(env []string) []string {
	var out []string
	for _, v := range env {
		name, _, _ := strings.Cut(v, "=")
		switch name {
		case "HOME", "LOGNAME", "PATH", "SHELL", "USER", "LANG", "TERM", "TMPDIR", "TZ":
			out = append(out, v)
		default:
			if strings.HasPrefix(name, "LC_") {
				out = append(out, v)
			}
		}
	}
	return out
}
