package cage_test

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/cage"
)

// TestBare: the program reads, writes, starts and reaches nothing, and knows what time it is.
func TestBare(t *testing.T) {
	if s := cage.Here(); s.Err != nil {
		t.Skip(s.Err)
	}
	me, err := os.Executable()
	must(t, err)
	me, err = filepath.EvalSymlinks(me)
	must(t, err)
	file := t.TempDir() + "/f"
	must(t, os.WriteFile(file, []byte("x"), 0o600))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer l.Close()
	for _, zone := range []string{"Asia/Tokyo", ""} {
		for _, caged := range []bool{false, true} {
			args := []string{me}
			if caged {
				args = append(cage.Bare(me), me)
			}
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Env = []string{"CAGE_TEST_BARE=1"}
			if zone != "" {
				cmd.Env = append(cmd.Env, "TZ="+zone)
			}
			cmd.Stdin = strings.NewReader(file + "\n" + l.Addr().String() + "\n")
			out, err := cmd.CombinedOutput()
			must(t, err)
			at := time.Unix(0, 0)
			if zone != "" {
				z, err := time.LoadLocation(zone)
				must(t, err)
				at = at.In(z)
			}
			want := "read write list start reach " + at.Format("15:04")
			if caged {
				want = at.Format("15:04")
			}
			if got := strings.TrimSpace(string(out)); got != want {
				t.Errorf("caged %v, in %q: %q, want %q", caged, zone, got, want)
			}
		}
	}
}

// bare is what it tries.
func bare(file, addr string) (did []string) {
	try := func(what string, err error) {
		if err == nil {
			did = append(did, what)
		}
	}
	_, err := os.ReadFile(file)
	try("read", err)
	try("write", os.WriteFile(file+".new", nil, 0o600))
	_, err = os.ReadDir(file[:strings.LastIndex(file, "/")])
	try("list", err)
	try("start", exec.Command("/bin/echo").Run())
	c, err := net.Dial("tcp", addr)
	try("reach", err)
	if err == nil {
		_ = c.Close()
	}
	return append(did, time.Unix(0, 0).Format("15:04"))
}
