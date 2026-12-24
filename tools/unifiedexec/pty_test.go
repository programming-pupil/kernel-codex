//go:build darwin || linux

package unifiedexec

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// onTerminal starts cmd on a new terminal, and returns the master. The
// command is killed at the end of the test.
func onTerminal(t *testing.T, cmd *exec.Cmd) *os.File {
	t.Helper()
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	attach(cmd, slave)
	err = cmd.Start()
	_ = slave.Close()
	if err != nil {
		_ = master.Close()
		t.Fatal(err)
	}
	_, kill := groupSignals(cmd.Process)
	t.Cleanup(func() {
		_ = kill()
		// Closed before the wait: on macOS a command does not exit for
		// good while the terminal holds output that nobody has read.
		_ = master.Close()
		_ = cmd.Wait()
	})
	return master
}

// readAll reads master to its end. The end is io.EOF on macOS and EIO on
// Linux, once the last one that had the slave open closed it.
func readAll(t *testing.T, master *os.File) string {
	t.Helper()
	if err := master.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if _, err := io.Copy(&b, master); os.IsTimeout(err) {
		t.Fatalf("the terminal is still open; read %q", b.String())
	}
	return b.String()
}

func TestPTYIsATerminalOfItsSize(t *testing.T) {
	master := onTerminal(t, exec.Command("/bin/sh", "-c",
		`for fd in 0 1 2; do [ -t $fd ] && echo $fd is a terminal; done; stty size; exec 3</dev/tty && echo it has a controlling terminal`))
	want := "0 is a terminal\r\n1 is a terminal\r\n2 is a terminal\r\n24 80\r\nit has a controlling terminal\r\n"
	if got := readAll(t, master); got != want { // the terminal turns \n into \r\n
		t.Errorf("got %q, want %q", got, want)
	}
}

// What is typed comes back: the terminal echoes it, before the command
// has read it.
func TestPTYTakesInputAndEchoesIt(t *testing.T) {
	master := onTerminal(t, exec.Command("/bin/sh", "-c", `read -r name; echo "hello, $name"`))
	if _, err := master.WriteString("kcodex\n"); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, master); got != "kcodex\r\nhello, kcodex\r\n" {
		t.Errorf("got %q", got)
	}
}

// Neither end leaks into a command started meanwhile: they are opened
// close-on-exec.
func TestPTYEndsAreCloseOnExec(t *testing.T) {
	master, slave, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	count := func() string {
		out, err := exec.Command("/bin/sh", "-c", "ls /dev/fd | wc -l").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	with := count()
	_ = slave.Close()
	_ = master.Close()
	if without := count(); with != without {
		t.Errorf("a command sees %s open files with a terminal open, %s without", with, without)
	}
}

func TestForegroundIsTheCommand(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", "echo ready; sleep 30")
	master := onTerminal(t, cmd)
	if _, err := io.ReadFull(master, make([]byte, len("ready\r\n"))); err != nil {
		t.Fatal(err)
	}
	pgid, err := foreground(master)
	if err != nil || pgid != cmd.Process.Pid {
		t.Errorf("foreground = %d, %v; want the command's group, %d", pgid, err, cmd.Process.Pid)
	}
}
