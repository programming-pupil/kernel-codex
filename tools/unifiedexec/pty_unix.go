//go:build darwin || linux

package unifiedexec

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// Lesson 51: a pseudoterminal, by the system's own calls. Go's standard
// library has no pty package; the few ioctls it takes are in package
// syscall, but for one or two names. Codex uses the portable-pty crate,
// or openpty of the C library (utils/pty/src/pty.rs).

func ioctl(fd uintptr, request, arg uintptr) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, arg); errno != 0 {
		return errno
	}
	return nil
}

// openPTY opens a new pseudoterminal and returns its two ends: master,
// which kcodex keeps, to read what the command writes and to type; and
// slave, the terminal itself, which the command gets as its stdin, stdout
// and stderr.
//
// Both are opened close-on-exec, in the same call that opens them: no
// other command, started at the same moment on another goroutine, can
// inherit them. One that held the master would keep this terminal alive
// after kcodex hung it up. master does not block, so that it has
// deadlines, and Close wakes a Read waiting on it.
func openPTY() (master, slave *os.File, err error) {
	m, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, os.NewSyscallError("open /dev/ptmx", err)
	}
	name, err := slaveName(uintptr(m))
	if err != nil {
		_ = syscall.Close(m)
		return nil, nil, os.NewSyscallError("name the terminal", err)
	}
	s, err := syscall.Open(name, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = syscall.Close(m)
		return nil, nil, os.NewSyscallError("open "+name, err)
	}
	if err = setSize(uintptr(s), termRows, termCols); err == nil {
		err = syscall.SetNonblock(m, true)
	}
	if err != nil {
		_ = syscall.Close(m)
		_ = syscall.Close(s)
		return nil, nil, os.NewSyscallError("set up the terminal", err)
	}
	return os.NewFile(uintptr(m), "/dev/ptmx"), os.NewFile(uintptr(s), name), nil
}

// setSize sets the size of the terminal slave is the slave of (on macOS,
// a master no one opened the slave of yet refuses). A new terminal has
// none, 0 by 0, and programs that lay out their output need one.
func setSize(slave uintptr, rows, cols uint16) error {
	size := struct{ rows, cols, xpixel, ypixel uint16 }{rows: rows, cols: cols}
	return ioctl(slave, syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&size)))
}

// foreground is the process group in the foreground of the terminal
// master is the end of: the one Ctrl-C goes to.
func foreground(master *os.File) (pgid int, err error) {
	conn, err := master.SyscallConn()
	if err != nil {
		return 0, err
	}
	var g int32
	if e := conn.Control(func(fd uintptr) {
		err = ioctl(fd, syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&g)))
	}); e != nil {
		return 0, e
	}
	return int(g), err
}

// interruptForeground sends that group SIGINT, as Ctrl-C does. With no
// group in the foreground, all of them gone, there is none to send it to;
// Linux then says 0, and kill takes -0 for the group kcodex is in, -1 for
// every process of the user.
func interruptForeground(master *os.File) error {
	pgid, err := foreground(master)
	if err != nil || pgid <= 1 {
		return err
	}
	if err := syscall.Kill(-pgid, syscall.SIGINT); !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// reply writes answer to the terminal master is the master of, as if it were typed,
// now or not at all: whoever calls it is who reads what the command writes, and must
// not wait for it to read. So it goes past the lock and the deadline of a write that
// may be waiting (typeIn): one that types a page, that is, at a command that has not
// taken it all, and asks something meanwhile; the answer then comes in between, as on
// any terminal. What does not fit is lost: that command does not read. Lesson 94.
func reply(master *os.File, answer []byte) {
	conn, err := master.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Control(func(fd uintptr) { _, _ = syscall.Write(int(fd), answer) }) // it does not block (openPTY)
}

// attach has cmd start on slave: its stdin, stdout and stderr, and the
// controlling terminal of the new session it leads. The kernel then
// sends the session what the terminal says: SIGINT for a Ctrl-C typed,
// SIGHUP once the master is closed. Codex's configure_child_terminal does
// the same, setsid and TIOCSCTTY, in the child.
func attach(cmd *exec.Cmd, slave *os.File) {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0} // Ctty: the child's fd 0
}
