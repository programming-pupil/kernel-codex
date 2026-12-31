package quota_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/quota"
)

// hear has k hear, now, that percent of five hours is used.
func hear(k *quota.Keeper, percent float64) { ask(k, func() float64 { return percent }) }

// ask has k ask a server that has used what now says when it is asked.
func ask(k *quota.Keeper, now func() float64) {
	asked, percent := time.Now(), now()
	heardAt(k, asked, time.Now(), percent)
}

// heardAt has k take in a reply that says percent: asked for then, and there at got.
func heardAt(k *quota.Keeper, asked, got time.Time, percent float64) {
	h := http.Header{}
	for name, v := range used(percent) {
		h.Set(name, v[0])
	}
	k.Heard(codexapi.Heard{Asked: asked, Got: got, Header: h})
}

// TestFileShared: what one process hears the next one knows, and says when it
// was; and of the two, one tells the user, once.
func TestFileShared(t *testing.T) {
	path := filepath.Join(t.TempDir(), "home", quota.File)
	a, b := quota.Open(path, "account"), quota.Open(path, "account")
	var told []string
	a.Watch(func(n quota.Notice) { told = append(told, fmt.Sprint("a ", n.Window.Used)) })
	b.Watch(func(n quota.Notice) { told = append(told, fmt.Sprint("b ", n.Window.Used)) })
	hear(a, 40)
	at := five(t, a).Got
	if w := five(t, b); w.Used != 40 || !w.Got.Equal(at) {
		t.Errorf("b knows %+v", w)
	}
	hear(a, 91)
	hear(b, 92)
	hear(a, 93)
	hear(b, 96)
	if want := []string{"a 91", "b 96"}; !slices.Equal(told, want) {
		t.Errorf("told %q, want %q", told, want)
	}
	if w := five(t, quota.Open(path, "account")); w.Used != 96 || w.Told != 95 {
		t.Errorf("a third knows %+v", w)
	}
	if gs := quota.Open(path, "another").Groups(); len(gs) != 0 {
		t.Errorf("another account knows %+v", gs)
	}
	if fi, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v, %v", fi.Mode(), err)
	}
}

// TestFileFails: a file that is damaged, a home that cannot be written to, a
// lock that somebody sits on: the Keeper goes on in memory, tells the user
// once, and nobody waits for long.
func TestFileFails(t *testing.T) {
	for _, c := range []struct {
		name string
		hurt func(t *testing.T, path string)
	}{
		{"damaged", func(t *testing.T, path string) { write(t, path, `{"account":{"groups":[{"id":`) }},
		{"another's", func(t *testing.T, path string) { write(t, path, `[1,2]`) }},
		{"null", func(t *testing.T, path string) { write(t, path, `null`) }},
		{"a directory in its place", func(t *testing.T, path string) { mkdir(t, path) }},
		{"a directory for a lock", func(t *testing.T, path string) { mkdir(t, path+".lock") }},
		{"locked", sitOn},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), quota.File)
			c.hurt(t, path)
			k := quota.Open(path, "account")
			n := 0
			k.Watch(func(quota.Notice) { n++ })
			start := time.Now()
			hear(k, 91)
			hear(k, 92)
			if w := five(t, k); w.Used != 92 || n != 1 {
				t.Errorf("knows %+v, told %d times", w, n)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("two replies waited %v", d)
			}
		})
	}
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(path, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// TestFileForgets: an account nobody has used for a month goes when the next
// one is written; the rest of the file stays.
func TestFileForgets(t *testing.T) {
	path := filepath.Join(t.TempDir(), quota.File)
	old := func(days int) string {
		at := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
		return fmt.Sprintf(`{"groups":[{"id":"codex","primary":{"used_percent":5,"window_minutes":10080,"asked":%q,"got":%q}}]}`, at, at)
	}
	write(t, path, `{"last week's":`+old(7)+`,"last year's":`+old(400)+`,"empty":{"groups":[]}}`)
	hear(quota.Open(path, "today's"), 40)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]any
	if err := json.Unmarshal(b, &all); err != nil || len(all) != 2 || all["last week's"] == nil || all["today's"] == nil {
		t.Errorf("%v: %s", err, b)
	}
}

// TestFileNoHeaders: a reply that says nothing of any limit writes no file.
func TestFileNoHeaders(t *testing.T) {
	dir := t.TempDir()
	quota.Open(filepath.Join(dir, quota.File), "account").Heard(codexapi.Heard{Asked: time.Now(), Got: time.Now(),
		Header: http.Header{"Date": {time.Now().UTC().Format(http.TimeFormat)}, "X-Request-Id": {"req_1"}}})
	if es, err := os.ReadDir(dir); err != nil || len(es) != 0 {
		t.Errorf("%v, %v", es, err)
	}
}

// TestFileSlept: a reply is there, and before its turn at the file comes the computer
// sleeps for a while. By then others have heard more. Theirs stays, though it is of a time
// long after that reply's, and nobody is told once more.
func TestFileSlept(t *testing.T) {
	path := filepath.Join(t.TempDir(), quota.File)
	a, b := quota.Open(path, "account"), quota.Open(path, "account")
	var told []string
	a.Watch(func(n quota.Notice) { told = append(told, fmt.Sprint("a ", n.Window.Used)) })
	b.Watch(func(n quota.Notice) { told = append(told, fmt.Sprint("b ", n.Window.Used)) })
	hear(a, 52)
	before := time.Now().Add(-17 * time.Minute)
	heardAt(b, before, before.Add(time.Second), 51)
	if want := []string{"a 52"}; !slices.Equal(told, want) {
		t.Errorf("told %q, want %q", told, want)
	}
	for who, k := range map[string]*quota.Keeper{"a": a, "b": b, "the next": quota.Open(path, "account")} {
		if w := five(t, k); w.Used != 52 {
			t.Errorf("%s knows of %v", who, w.Used)
		}
	}
}

// TestFileCrowd: many processes at once, of two accounts. Nobody's news is
// lost, no level is told of twice, no half-written file is ever read, and
// nothing is left lying about.
func TestFileCrowd(t *testing.T) {
	quota.Patient(t, time.Minute) // on a busy machine one goes on without the file, and then tells once more
	dir := t.TempDir()
	path := filepath.Join(dir, quota.File)
	var mu sync.Mutex
	told := map[string]int{}
	var requests [2]atomic.Int64 // what each account has sent, by anybody
	var wg sync.WaitGroup
	for i := range 6 {
		account := fmt.Sprint("account", i%2)
		k := quota.Open(path, account)
		k.Watch(func(n quota.Notice) {
			mu.Lock()
			defer mu.Unlock()
			told[fmt.Sprint(account, " ", n.Window.Told)]++
		})
		wg.Go(func() {
			for range 40 {
				ask(k, func() float64 { return 20 + 0.65*float64(requests[i%2].Add(1)) })
				if b, err := os.ReadFile(path); err != nil || !json.Valid(b) {
					t.Errorf("%v: %s", err, b)
				}
			}
		})
	}
	wg.Wait()
	for _, account := range []string{"account0", "account1"} {
		if w := five(t, quota.Open(path, account)); w.Used != 98 { // 120 requests
			t.Errorf("%s: %+v", account, w)
		}
	}
	if len(told) != 8 {
		t.Errorf("told of %d levels, want 4 of each account", len(told))
	}
	for what, n := range told {
		if n != 1 {
			t.Errorf("%s: told %d times", what, n)
		}
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if got := strings.Join(names, " "); got != "limits.json limits.json.lock" {
		t.Errorf("left behind: %s", got)
	}
}
