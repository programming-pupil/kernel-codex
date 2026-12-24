package diff

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHunks(t *testing.T) {
	ten := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	tests := []struct {
		name, old, new, want string
		added, deleted       int
	}{
		{"nothing", "a\n", "a\n", "", 0, 0},
		{"a line changed, three around it", ten, strings.Replace(ten, "5\n", "five\n", 1),
			"@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+five\n 6\n 7\n 8\n", 1, 1},
		{"six lines between: one hunk", ten, strings.NewReplacer("2\n", "", "9\n", "").Replace(ten),
			"@@ -1,10 +1,8 @@\n 1\n-2\n 3\n 4\n 5\n 6\n 7\n 8\n-9\n 10\n", 0, 2},
		{"seven lines between: two", "0\n" + ten, strings.NewReplacer("0\n1\n", "1\n", "9\n", "").Replace("0\n" + ten),
			"@@ -1,4 +1,3 @@\n-0\n 1\n 2\n 3\n@@ -7,5 +6,4 @@\n 6\n 7\n 8\n-9\n 10\n", 0, 2},
		{"from nothing", "", "a\nb\n", "@@ -0,0 +1,2 @@\n+a\n+b\n", 2, 0},
		{"to nothing", "a\n", "", "@@ -1 +0,0 @@\n-a\n", 0, 1},
		{"the last newline comes", "a\nb", "a\nb\n",
			"@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n", 1, 1},
		{"no last newline in either", "a\nb", "c\nb",
			"@@ -1,2 +1,2 @@\n-a\n+c\n b\n\\ No newline at end of file\n", 1, 1},
		{"CRLF stays", "a\r\nb\r\n", "a\r\nc\r\n", "@@ -1,2 +1,2 @@\n a\r\n-b\r\n+c\r\n", 1, 1},
	}
	for _, tt := range tests {
		got, added, deleted := hunks(tt.old, tt.new)
		if got != tt.want || added != tt.added || deleted != tt.deleted {
			t.Errorf("%s: +%d -%d, want +%d -%d\n%s\nwant\n%s", tt.name, added, deleted, tt.added, tt.deleted, got, tt.want)
		}
	}
}

// TestSameIsShortest checks the blocks of texts made at random: they are
// the same lines in both, in order; and no way is shorter, as the slow way
// to count, a table of every two lines, says. With a limit too low to find
// the shortest, they are still the same lines in both.
func TestSameIsShortest(t *testing.T) {
	r := rand.New(rand.NewPCG(57, 1))
	random := func() []string {
		lines := make([]string, r.IntN(30))
		for i := range lines {
			lines[i] = string(rune('a' + r.IntN(4)))
		}
		return lines
	}
	for range 3000 {
		a, b := random(), random()
		for _, most := range []int{maxEdits, 5, 1} {
			kept, at := 0, block{}
			for _, bl := range same(a, b, most) {
				if bl.n == 0 || bl.a < at.a || bl.b < at.b {
					t.Fatalf("%q -> %q, limit %d: block %+v after %+v", a, b, most, bl, at)
				}
				for i := range bl.n {
					if a[bl.a+i] != b[bl.b+i] {
						t.Fatalf("%q -> %q, limit %d: block %+v: %q is not %q", a, b, most, bl, a[bl.a+i], b[bl.b+i])
					}
				}
				kept += bl.n
				at = block{a: bl.a + bl.n, b: bl.b + bl.n}
			}
			if want := longest(a, b); most == maxEdits && kept != want {
				t.Fatalf("%q -> %q: %d lines kept, %d could be", a, b, kept, want)
			}
		}
	}
}

// longest is how many lines a and b can have in common, in order.
func longest(a, b []string) int {
	row := make([]int, len(b)+1)
	for i := range a {
		diagonal := 0
		for j := range b {
			up := row[j+1]
			if a[i] == b[j] {
				row[j+1] = diagonal + 1
			} else {
				row[j+1] = max(up, row[j])
			}
			diagonal = up
		}
	}
	return row[len(b)]
}

// TestLargeRewrite: two texts of 20,000 lines with little in common take
// no time to speak of, and give the same diff every time. Codex bounds
// the time (large_rewrite_returns_promptly_and_preserves_exact_content).
func TestLargeRewrite(t *testing.T) {
	var old, new strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&old, "old %d\n", i)
		fmt.Fprintf(&new, "new %d\n", i)
		if i%50 == 0 {
			old.WriteString("both " + strconv.Itoa(i) + "\n")
			new.WriteString("both " + strconv.Itoa(i) + "\n")
		}
	}
	start := time.Now()
	text, added, deleted := hunks(old.String(), new.String())
	took := time.Since(start)
	t.Logf("%d lines came, %d went, in %v", added, deleted, took)
	if took > 10*time.Second { // a second at most; the race detector is slow
		t.Errorf("it took %v", took)
	}
	if again, _, _ := hunks(old.String(), new.String()); again != text {
		t.Error("another diff the second time")
	}
	var got strings.Builder // the new file, from the diff's lines: its hunks cover all
	for line := range strings.Lines(text) {
		if line[0] == ' ' || line[0] == '+' {
			got.WriteString(line[1:])
		}
	}
	if got.String() != new.String() {
		t.Error("the lines of the diff do not make the new file")
	}
}

func BenchmarkHunks(b *testing.B) {
	var old strings.Builder
	for i := range 5000 {
		fmt.Fprintf(&old, "line %d\n", i)
	}
	for _, every := range []int{5000, 500, 50, 5, 1} {
		var new strings.Builder
		i := 0
		for line := range strings.Lines(old.String()) {
			if i%every == every/2 {
				line = "changed " + line
			}
			new.WriteString(line)
			i++
		}
		b.Run(fmt.Sprintf("%d of 5000 lines", 5000/every), func(b *testing.B) {
			for b.Loop() {
				hunks(old.String(), new.String())
			}
		})
	}
}
