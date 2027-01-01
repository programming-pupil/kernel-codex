//go:build darwin || linux

package pluginhost

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/internal/procgroup"
)

// TestMain: this test binary is also the keeper, a program that has a plugin
// and is killed, and one that a plugin starts, and that leaves for a session
// of its own with the pipes it was given. They all end by themselves, too.
func TestMain(m *testing.M) {
	if ServeKeeper(os.Args, os.Stdin) {
		return
	}
	switch strings.Join(os.Args[1:], " ") {
	case "holds a plugin": // that does not care that anything ends
		h := newHost([]Plugin{shell("stays", children(os.Getenv("PIDS"), `trap "" TERM`)+"; trap '' TERM", "text=x", "sleep 60")}, patient, nil,
			func(l Line) { fmt.Println(l.Text, l.Err) })
		h.Update(State{})
		time.Sleep(time.Minute)
		return
	case "has a file open": // number 3, that its plugin looks for
		done := make(chan Line)
		h := newHost([]Plugin{shell("looks", "", `text=closed; if (: <&3) 2>/dev/null; then text=open; fi`, "")}, patient, nil,
			func(l Line) { done <- l })
		h.Update(State{})
		fmt.Println(<-done)
		h.Close()
		return
	case "gets away":
		cmd := exec.Command("/bin/sleep", "30")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			panic(err)
		}
		fmt.Fprintln(os.Stdin, cmd.Process.Pid) // the test has a file there
		return
	}
	os.Exit(m.Run())
}

func self(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// shell is a plugin written in sh: it does SETUP before it is ready, ANSWER
// for each question, with the text in $text, and BYE when there are no more.
func shell(name, setup, answer, bye string) Plugin {
	return Plugin{Name: name, Command: "/bin/sh", Args: []string{"-c", strings.NewReplacer("SETUP", setup, "ANSWER", answer, "BYE", bye).Replace(`
SETUP
echo '{"type":"ready","protocol":1}'
while read -r ask; do
	id=${ask#*'"id":'}; id=${id%%,*}
	ANSWER
	echo '{"type":"line","id":'$id',"text":"'"$text"'"}'
done
BYE`)}}
}

// patient are limits for tests that start real programs, on a machine that
// may have a lot else to do: what is to come in time is not what they test.
var patient = Limits{Start: time.Minute, Answer: time.Minute, Grace: 20 * time.Second, Memory: 1 << 40, Starts: 3, Per: time.Hour}

// shows runs p for as many questions as there are, and returns what was shown.
func shows(t *testing.T, l Limits, p Plugin, questions int) string {
	t.Helper()
	s := &screen{}
	h := newHost([]Plugin{p}, l, nil, s.show)
	for range questions {
		h.Update(State{})
		if h.Settle(3*time.Minute) != nil {
			t.Error("no answer")
		}
	}
	h.Close()
	return s.String()
}

// running are the processes whose numbers are in file, one a line, that run.
func running(t *testing.T, file string) (all, run []int) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		if err != nil || pid <= 1 {
			t.Fatalf("a process of the number %q", f)
		}
		all = append(all, pid)
		if _, ok := procgroup.Resident(pid); ok {
			run = append(run, pid)
		}
	}
	return all, run
}

// allGone checks that n processes wrote their numbers to file, and that none
// of them runs, or for long.
func allGone(t *testing.T, file string, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		all, run := running(t, file)
		if len(all) < n {
			t.Fatalf("%d of its processes are known, want %d", len(all), n)
		}
		if run == nil {
			return
		}
		if time.Now().After(end) {
			for _, pid := range run {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			t.Fatalf("%d of its processes run on: %d", len(run), run)
		}
	}
}

func TestProgram(t *testing.T) {
	got := shows(t, patient, shell("counts", "", `n=$((n+1)); text="asked $n times"`, ""), 3)
	if want := "counts: asked 1 times\ncounts: asked 2 times\ncounts: asked 3 times"; got != want {
		t.Errorf("shown:\n%s\nwant:\n%s", got, want)
	}
}

func TestNoProgram(t *testing.T) {
	got := shows(t, patient, Plugin{Name: "none", Command: "/no/such/program"}, 1)
	if !strings.HasPrefix(got, "none: ! it cannot be started: ") {
		t.Errorf("shown: %s", got)
	}
}

// children starts two in the background, and writes their numbers and the
// shell's own to file. The second does TRAP first.
func children(file, trap string) string {
	return strings.NewReplacer("FILE", "'"+file+"'", "TRAP", trap).Replace(`
sleep 60 & echo $! >>FILE
sh -c 'TRAP; echo $$ >>"$0"; sleep 60' FILE &
echo $$ >>FILE
i=0; while [ "$(wc -l <FILE)" -lt 3 ] && [ $i -lt 3000 ]; do i=$((i+1)); sleep 0.01; done`)
}

// TestHangs: a plugin that does not answer is gone, and so is what it
// started. Before that it could put its things away.
func TestHangs(t *testing.T) {
	dir := t.TempDir()
	pids, lock := filepath.Join(dir, "pids"), filepath.Join(dir, "index.lock")
	l := patient
	l.Answer = 200 * time.Millisecond
	setup := children(pids, ":") + `; : >'` + lock + `'; trap 'rm "` + lock + `"; exit' TERM`
	got := shows(t, l, shell("hangs", setup, "i=0; while [ $i -lt 6000 ]; do i=$((i+1)); sleep 0.01; done", ""), 1)
	if want := "hangs: ! it did not answer within 200ms, and was ended"; !strings.HasPrefix(got, want) { // some shells say on stderr that they were
		t.Errorf("shown:\n%s\nwant:\n%s", got, want)
	}
	allGone(t, pids, 3)
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Errorf("its lock is still there: %v", err)
	}
}

// TestDies: a plugin that dies leaves nobody, not even one that does not
// care for SIGTERM, and what it died of is told.
func TestDies(t *testing.T) {
	pids := filepath.Join(t.TempDir(), "pids")
	l := patient
	l.Grace = 100 * time.Millisecond
	got := shows(t, l, shell("dies", children(pids, `trap "" TERM`), `echo 'Traceback:' >&2; printf 'ValueError: no\033[2J branch\n\n' >&2; exit 3`, ""), 1)
	if want := "dies: ! it ended: exit status 3. The last on its stderr: ValueError: no[2J branch"; got != want {
		t.Errorf("shown:\n%s\nwant:\n%s", got, want)
	}
	allGone(t, pids, 3)
}

// TestLeaves: told to end, a plugin does so by itself, and is given the time.
func TestLeaves(t *testing.T) {
	dir := t.TempDir()
	pids, note := filepath.Join(dir, "pids"), filepath.Join(dir, "note")
	l := patient
	shows(t, l, shell("leaves", `echo $$ >'`+pids+`'`, "text=x", `sleep 0.2; echo bye >'`+note+`'`), 1)
	allGone(t, pids, 1)
	if b, _ := os.ReadFile(note); string(b) != "bye\n" {
		t.Errorf("it was not let finish: %q", b)
	}
}

// TestAnswersAndDies: the answer lies in the pipe when the plugin is gone,
// and somebody still holds the pipe.
func TestAnswersAndDies(t *testing.T) {
	l := patient
	l.Grace = 10 * time.Millisecond
	for range 10 {
		p := shell("once", `sleep 60 &`, `echo '{"type":"line","id":1,"text":"the end"}'; exit 0`, "")
		got := shows(t, l, p, 1)
		if got != "once: the end" && got != "once: the end\nonce: ! it ended: exit status 0" { // whether Close was first
			t.Fatalf("shown:\n%s", got)
		}
	}
}

// TestGetsAway: a process that leaves the group is not found; that is said in
// the documentation. But it does not hold up kcodex, though it has the pipes.
func TestGetsAway(t *testing.T) {
	pids := filepath.Join(t.TempDir(), "pids")
	l := patient
	l.Grace = 100 * time.Millisecond
	start := time.Now()
	shows(t, l, shell("sly", `'`+self(t)+`' gets away <>'`+pids+`'`, "exit 1", ""), 1)
	if took := time.Since(start); took > 25*time.Second { // the sleep takes 30
		t.Errorf("it took %v", took)
	}
	all, run := running(t, pids)
	if len(all) != 1 {
		t.Fatalf("%d got away", len(all))
	}
	for _, pid := range run {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	if run == nil {
		t.Error("it is gone: then the documentation is wrong")
	}
}

// TestKeeper: a program that is killed has no time to end its plugins. One
// that ignores all there is to ignore is gone all the same.
func TestKeeper(t *testing.T) {
	pids := filepath.Join(t.TempDir(), "pids")
	cmd := exec.Command(self(t), "holds a plugin")
	cmd.Env = append(cmd.Environ(), "PIDS="+pids)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n') // the plugin has answered
	if line != "x <nil>\n" {
		t.Errorf("%q, %v", line, err)
	}
	if _, run := running(t, pids); len(run) != 3 {
		t.Errorf("%d run, want 3", len(run))
	}
	_ = cmd.Process.Kill() // -9
	_ = cmd.Wait()
	allGone(t, pids, 3)
}

// TestKeep: it ends those it has not been told are gone, and no others.
func TestKeep(t *testing.T) {
	start := func() *exec.Cmd {
		cmd := exec.Command("/bin/sh", "-c", "sleep 60 & sleep 60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = procgroup.End(cmd.Process, 0); _ = cmd.Wait() })
		return cmd
	}
	a, b := start(), start()
	keep(strings.NewReader(fmt.Sprintf("+%d\n+%d\n+0\n+1\n-1\nx\n\n-%d\n", a.Process.Pid, b.Process.Pid, a.Process.Pid)), 10*time.Millisecond)
	if len(procgroup.Members(a.Process.Pid)) == 0 {
		t.Error("the one that it was to forget is gone")
	}
	if left := procgroup.Members(b.Process.Pid); left != nil {
		t.Errorf("%d of the other are left", left)
	}
}

// TestKeeperStays: "killall kcodex" is not for the keeper: it has the same
// name, and is the one that has something to do then.
func TestKeeperStays(t *testing.T) {
	pids := filepath.Join(t.TempDir(), "pids")
	victim := exec.Command("/bin/sh", "-c", `echo $$ >"$0"; echo; sleep 60`, pids)
	victim.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := victim.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	k := exec.Command(self(t), keeperArg)
	in, err := k.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []*exec.Cmd{victim, k} {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	// More than a pipe holds: once it is written, the keeper has begun to read.
	fmt.Fprintf(in, "+%d\n%s", victim.Process.Pid, strings.Repeat("\n", 1<<18))
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		_ = k.Process.Signal(sig)
	}
	_ = in.Close()
	if err := k.Wait(); err != nil {
		t.Errorf("the keeper: %v", err)
	}
	_ = victim.Wait()
	allGone(t, pids, 1)
}

// TestKeeperGone: without its keeper a plugin goes on, and the next one has a
// new keeper, that knows of both.
func TestKeeperGone(t *testing.T) {
	var k keeper
	defer k.close()
	if err := k.watch(1 << 30); err != nil { // no such group
		t.Fatal(err)
	}
	first := k.in
	_ = first.Close()
	if err := k.watch(1<<30 + 1); err != nil {
		t.Fatal(err)
	}
	if k.in == first || len(k.groups) != 2 {
		t.Errorf("the same keeper, or %d groups, want 2", len(k.groups))
	}
}

// TestMemory: what counts is what the plugin takes with all it has started.
// Here that is two that take 100 MB each: neither is over the limit.
func TestMemory(t *testing.T) {
	l := patient
	l.Grace, l.Memory = 100*time.Millisecond, 150<<20
	const eat = "dd if=/dev/zero of=/dev/null bs=100000000 count=200 2>/dev/null &"
	got := shows(t, l, shell("eats", "", eat+eat+" wait", ""), 1)
	if want := "eats: ! it took more than 150 MB of memory, with what it had started, and was ended"; !strings.HasPrefix(got, want) {
		t.Errorf("shown:\n%s\nwant:\n%s", got, want)
	}
}

// TestSurroundings: what a plugin sees of kcodex's.
func TestSurroundings(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "not a real one")
	t.Setenv("LC_TIME", "C")
	got := shows(t, patient, shell("looks", "", `text="$(pwd) ${OPENAI_API_KEY-none} $LC_TIME ${PATH:+path}"`, ""), 1)
	if got != "looks: / none C path" {
		t.Errorf("shown: %s", got)
	}
}

// TestOnlyThree: a file kcodex was started with is not for its plugins.
func TestOnlyThree(t *testing.T) {
	f, err := os.Open(self(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command(self(t), "has a file open")
	cmd.ExtraFiles = []*os.File{f}
	out, err := cmd.CombinedOutput()
	if string(out) != "{looks closed <nil>}\n" {
		t.Errorf("%s%v", out, err)
	}
}

func TestTail(t *testing.T) {
	tl := &tail{most: 10}
	if tl.line() != "" {
		t.Error("nothing has a last line")
	}
	for _, w := range []string{"one\n", "two\n", strings.Repeat("x", 100) + "\nlast\n", " \n"} {
		if n, err := tl.Write([]byte(w)); n != len(w) || err != nil {
			t.Errorf("Write = %d, %v", n, err)
		}
	}
	if len(tl.b) != 10 || tl.line() != "last" {
		t.Errorf("kept %q, the last line %q", tl.b, tl.line())
	}
}

// TestClosedWhileStarting: Close at any moment of a real plugin's life, from
// before its first line to its last, leaves nobody.
func TestClosedWhileStarting(t *testing.T) {
	dir := t.TempDir()
	for i := range 40 {
		pids := filepath.Join(dir, strconv.Itoa(i))
		s := &screen{}
		l := patient
		l.Grace = 50 * time.Millisecond
		h := newHost([]Plugin{shell("short", `echo $$ >'`+pids+`'; sleep 60 & echo $! >>'`+pids+`'`, "text=x", "sleep 60")}, l, nil, s.show)
		h.Update(State{})
		time.Sleep(time.Duration(rand.IntN(30)) * time.Millisecond)
		h.Close()
		if strings.Contains(s.String(), "!") {
			t.Errorf("shown: %s", s)
		}
		if _, err := os.Stat(pids); err == nil { // it got as far as that
			allGone(t, pids, 0)
		}
	}
}
