package cage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"
)

// seatbeltPath is the program, and never one of that name from PATH: whoever can put a file there would be the one who
// decides what the cage is. Who can change this one has no need to.
const seatbeltPath = "/usr/bin/sandbox-exec"

var here = sync.OnceValue(func() System {
	s := System{Name: "seatbelt", Args: (*Plan).seatbeltArgs, bare: seatbeltBare}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, seatbeltPath, "-p", `(version 1) (allow default) (deny file-write* (literal "/"))`, "--", "/usr/bin/true")
	cmd.Env = []string{} // it is no command of anybody's
	if out, err := cmd.CombinedOutput(); err != nil {
		if bytes.Contains(out, []byte("sandbox_apply")) {
			err = errInOne
		} else if out := bytes.TrimSpace(out); len(out) > 0 {
			err = fmt.Errorf("%w: %s", err, out)
		}
		s.Err = fmt.Errorf("%s: %w", seatbeltPath, err)
	}
	return s
})

// errInOne is sandbox_apply: Operation not permitted.
var errInOne = errors.New("kcodex itself runs in a sandbox, and macOS lets nobody make one inside another")

// seatbeltArgs is what stands before a command for it to run by p.
func (p *Plan) seatbeltArgs() ([]string, error) {
	rules, paths, err := p.Rules(false)
	if err != nil {
		return nil, err
	}
	args := []string{seatbeltPath, "-p", rules}
	for i, path := range paths {
		args = append(args, fmt.Sprintf("-DP%d=%s", i, path))
	}
	return append(args, "--"), nil
}

// seatbeltBare are Bare's rules. A Go program does not come as far as main without the last two: every program reads
// what the folders at the top of the disk are called, and Go asks how big a page of memory is. And a script has a
// clock, which shows the time of the place that TZ or the system says.
func seatbeltBare(path string) []string {
	return []string{seatbeltPath, "-p", `(version 1)
(deny default)
(allow process-exec (literal (param "ME")))
(allow file-read-metadata file-read-data (subpath "/usr/share/zoneinfo") (subpath "/usr/share/zoneinfo.default") (subpath "/private/var/db/timezone") (literal "/private/etc/localtime") (literal "/etc") (literal "/var"))
(allow file-read-data (literal "/"))
(allow sysctl-read)`, "-DME=" + path, "--"}
}
