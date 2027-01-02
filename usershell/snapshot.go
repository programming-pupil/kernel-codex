package usershell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
)

// Lesson 54: the snapshots of a session.

// SubDir is the folder of the snapshots in the kcodex home: Codex's name
// for it, in its own.
const SubDir = "shell_snapshots"

// SnapshotTimeout is how long the user's startup files may take before
// kcodex gives up on a snapshot: Codex's SNAPSHOT_TIMEOUT.
const SnapshotTimeout = 10 * time.Second

// snapshotRetention is how long a snapshot nobody uses is left where it
// is: one whose session ended without deleting it, killed, say. Codex's
// SNAPSHOT_RETENTION.
const snapshotRetention = 3 * 24 * time.Hour

// Snapshot is what the user's startup files set up, written down as a
// script a shell of the same kind can source: a few milliseconds, however
// long the files take.
type Snapshot struct {
	shell Shell
	path  string
	names *Names // what it sets up, by name. Lesson 111
}

// Args is the command that runs line in s, as Shell.Args does for a login
// shell, but with the snapshot instead of the startup files. again are
// variables to set once more after the snapshot, which may have set them
// too: what kcodex says of colors and pagers is to stand, whatever a
// startup file says. They are in the command line, where ps shows them to
// anyone: no secret goes there. Codex does not set these again, and there
// TERM is what the user's terminal says.
//
// The line runs in the shell that sourced the snapshot, through eval: read
// before that, an alias in it would not be expanded. Codex ran it there
// too, at first; then a snapshot of a zsh, sourced by the bash the model
// asked for, was a syntax error, and since then Codex has the user's shell
// source it and exec the shell of the command. A shell that exec starts
// has the variables only: no function, no alias, no option. kcodex does so
// only if s is not the kind the snapshot is of.
//
// -f and -p keep the shell from the files even a -c reads, ~/.zshenv and
// $BASH_ENV: the snapshot has what they set up.
func (n *Snapshot) Args(s Shell, line string, again [][2]string) []string {
	var b strings.Builder
	fmt.Fprintf(&b, "\\builtin . %s >/dev/null 2>&1\n", quote(n.path))
	if len(again) > 0 {
		b.WriteString("\\builtin export")
		for _, v := range again {
			b.WriteString(" " + v[0] + "=" + quote(v[1]))
		}
		b.WriteString("\n")
	}
	if s.Kind == n.shell.Kind {
		b.WriteString("\\builtin eval " + quote(line))
	} else {
		b.WriteString("\\builtin exec " + quote(s.Path) + " -c " + quote(line))
	}
	return []string{n.shell.Path, n.shell.bare(), b.String()}
}

// quote is s as one word of a command line, whatever is in it.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// bare are the flags to run a script with none of the user's files read.
func (s Shell) bare() string {
	if s.Kind == Zsh {
		return "-fc"
	}
	return "-pc"
}

// SnapshotOptions say whose snapshots to take, and where to keep them.
type SnapshotOptions struct {
	Shell Shell  // the user's: bash or zsh
	Dir   string // the folder of the files; made if it is not there
	ID    string // the session's id: its files' names begin with it
	// Env is where the commands get their environment from. The startup
	// files run with what its policy leaves, as they would in a login
	// shell of the command's: Codex runs them with all kcodex has.
	Env shellenv.Env
	// Report, if not nil, is told why a snapshot could not be taken.
	Report func(error)

	timeout time.Duration // tests only; 0: SnapshotTimeout
}

// Snapshots are a session's snapshots: one for each directory its turns
// run in, since startup files may set up a directory's own things. nil has
// none, and takes none.
type Snapshots struct {
	o      SnapshotOptions
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.Mutex
	closed bool
	byDir  map[string]*Snapshot // nil while it is being taken, and if it could not be
	last   *Snapshot            // the last one taken. Lesson 111
	first  chan struct{}        // closed once the first was taken, or could not be
	once   sync.Once
}

// NewSnapshots makes the snapshots of a session, none taken yet; nil if
// shells of o.Shell's kind have none: sh cannot list its functions.
// Close deletes them.
func NewSnapshots(o SnapshotOptions) *Snapshots {
	if captures[o.Shell.Kind].script == "" || o.Dir == "" {
		return nil
	}
	if o.timeout == 0 {
		o.timeout = SnapshotTimeout
	}
	s := &Snapshots{o: o, byDir: map[string]*Snapshot{}, first: make(chan struct{})}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

// Prepare has the snapshot for dir taken, in the background, unless it was
// before; the directory of the process if "". It is called as a session
// starts, and as each of its turns does: that also marks the file as in
// use, for other sessions' clean.
func (s *Snapshots) Prepare(dir string) {
	if s == nil {
		return
	}
	dir = clean(dir)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if n, asked := s.byDir[dir]; asked {
		if n == nil {
			return // on its way, or not to be had: not tried again
		}
		now := time.Now()
		if os.Chtimes(n.path, now, now) == nil {
			return
		}
		// Gone: this session did nothing for days, and another cleaned up.
	}
	s.byDir[dir] = nil
	s.wg.Go(func() {
		defer s.once.Do(func() { close(s.first) })
		if err := s.take(dir); err != nil && s.o.Report != nil && s.ctx.Err() == nil {
			s.o.Report(err)
		}
	})
}

// Ready is the snapshot for a command in dir, if there is one by now. It
// does not wait for one on its way: the command would wait for startup
// files that may take seconds, or never end. It runs in a login shell
// then, as Codex has it (peek, core/src/session/turn_context.rs). A
// directory below the session's has no snapshot either: what the files set
// up there may be other things.
func (s *Snapshots) Ready(dir string) *Snapshot {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	n := s.byDir[clean(dir)]
	s.mu.Unlock()
	if n == nil || !isFile(n.path) { // gone: a shell would run the line without it, and say nothing
		return nil
	}
	return n
}

// Close stops what is being taken, waits for it to end, and deletes the
// files. Commands that run are past them: a shell reads its snapshot as it
// starts.
func (s *Snapshots) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
	for _, n := range s.byDir {
		if n != nil {
			_ = os.Remove(n.path)
		}
	}
}

// clean is dir as an absolute path, to compare it with another.
func clean(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// Path is the file it is in; "" for nil: a command that is held to some files has to be let read it. Lesson 120.
func (n *Snapshot) Path() string {
	if n == nil {
		return ""
	}
	return n.path
}

// take takes the snapshot for dir. The file gets its name only once a
// shell has sourced it without an error: nobody ever sees one that is
// half written, or that no shell can read. And whoever sees it finds it
// Ready: both happen under the lock (Lesson 76).
func (s *Snapshots) take(dir string) error {
	sh, tooLong := s.o.Shell, fmt.Errorf("the startup files of %s took more than %v", s.o.Shell.Path, s.o.timeout)
	ctx, cancel := context.WithTimeoutCause(s.ctx, s.o.timeout, tooLong)
	defer cancel()
	cmd := &exec.Cmd{Dir: dir}
	s.o.Env.Set(cmd, shellenv.Command{})
	env := withoutTerminal(cmd.Env)
	st, err := capture(ctx, sh, dir, env)
	if err != nil {
		return err
	}
	// A startup file may set PATH anew, not add to it (Lesson 55).
	st.exports = s.o.Env.WithPathFirst(st.exports)
	// 0700, 0600: what the files set up may hold keys. Codex's have the
	// umask's, which others can read as a rule.
	if err := os.MkdirAll(s.o.Dir, 0o700); err != nil {
		return err
	}
	removeStale(s.o.Dir, time.Now())
	f, err := os.CreateTemp(s.o.Dir, s.o.ID+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.WriteString(st.script(sh.Kind, env, s.o.Env.Policy))
	if err = errors.Join(err, f.Close()); err == nil {
		err = check(ctx, sh, f.Name(), dir, env)
	}
	path := strings.TrimSuffix(f.Name(), ".tmp") + ".sh"
	if err == nil {
		s.mu.Lock()
		if err = os.Rename(f.Name(), path); err == nil {
			s.last = &Snapshot{shell: sh, path: path, names: st.names(env, s.o.Env.Policy)}
			s.byDir[dir] = s.last
		}
		s.mu.Unlock()
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// check has a shell source the file at path, as a command's will, but stop
// at the first error.
func check(ctx context.Context, sh Shell, path, dir string, env []string) error {
	cmd := exec.CommandContext(ctx, sh.Path, sh.bare(), "set -e; . "+quote(path))
	cmd.Dir, cmd.Env = dir, env
	ownGroup(cmd)
	err := cmd.Run()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if err != nil {
		return fmt.Errorf("%s cannot read back what its startup files set up: %w", sh.Path, err)
	}
	return nil
}

// withoutTerminal is env but for the id Terminal.app gives each window: a
// login shell that sees it, on macOS, restores the window's last session,
// and writes one down as it ends.
func withoutTerminal(env []string) []string {
	var out []string
	for _, v := range env {
		if !strings.HasPrefix(v, "TERM_SESSION_ID=") {
			out = append(out, v)
		}
	}
	return out
}

// removeStale deletes the snapshots in dir no session has used for
// snapshotRetention: theirs ended without deleting them. Codex goes by
// when the session's own file was last written, and deletes any file whose
// name it cannot read; here a session in use marks its snapshot (Prepare),
// and only what kcodex names is deleted.
func removeStale(dir string, now time.Time) {
	entries, _ := os.ReadDir(dir) // unreadable: nothing to delete
	for _, e := range entries {
		if ext := filepath.Ext(e.Name()); ext != ".sh" && ext != ".tmp" {
			continue
		}
		if fi, err := e.Info(); err == nil && now.Sub(fi.ModTime()) > snapshotRetention {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
