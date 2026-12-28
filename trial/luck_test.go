package trial

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
)

// TestLuck: numbers one can count by hand. Three cards good and three not:
// of the 20 ways to deal three to B, one gives it all the good ones.
func TestLuck(t *testing.T) {
	for _, tt := range []struct {
		tasks []Tally
		want  *big.Rat
	}{
		{[]Tally{{3, 0, 3}}, big.NewRat(1, 20)},
		{[]Tally{{1, 0, 1}}, big.NewRat(1, 2)},
		{[]Tally{{2, 0, 2}}, big.NewRat(1, 6)},
		{[]Tally{{3, 3, 0}}, big.NewRat(1, 1)},
		{[]Tally{{5, 5, 5}}, big.NewRat(1, 1)}, // all good: every deal is this one
		{[]Tally{{5, 0, 0}}, big.NewRat(1, 1)},
		{[]Tally{{10, 0, 10}}, big.NewRat(1, 184756)},
		{[]Tally{{1, 0, 1}, {1, 0, 1}}, big.NewRat(1, 4)}, // two tosses: not 1/6, as if it were one task
		{nil, big.NewRat(1, 1)},
	} {
		if got := Luck(tt.tasks...); got.Cmp(tt.want) != 0 {
			t.Errorf("%v: %s, want %s", tt.tasks, got, tt.want)
		}
	}
}

// TestLuckIsAShuffle: the count comes out as a shuffle does, of two tasks
// one of which is much harder than the other.
func TestLuckIsAShuffle(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, tasks := range [][]Tally{{{10, 6, 8}}, {{10, 1, 4}, {6, 5, 6}}, {{20, 9, 14}}} {
		const deals = 40000
		big, lead := 0, 0
		for _, task := range tasks {
			lead += task.B - task.A
		}
		for range deals {
			got := 0
			for _, task := range tasks {
				cards := make([]int, 2*task.Runs)
				for i := range task.A + task.B {
					cards[i] = 1
				}
				r.Shuffle(len(cards), func(i, j int) { cards[i], cards[j] = cards[j], cards[i] })
				for i, c := range cards {
					if i < task.Runs {
						got += c
					} else {
						got -= c
					}
				}
			}
			if got >= lead {
				big++
			}
		}
		want, _ := Luck(tasks...).Float64()
		if got := float64(big) / deals; math.Abs(got-want) > 0.012 {
			t.Errorf("%v: %.4f of the shuffles, counted %.4f", tasks, got, want)
		}
	}
}

// TestBetter: 6 and 8 of 10 is what luck does all the time; 0 and 3 of 3 is
// just rare enough, 0 and 2 of 3 is not. What is not better need not be
// worse.
func TestBetter(t *testing.T) {
	for _, tt := range []struct {
		tasks         []Tally
		better, worse bool
	}{
		{[]Tally{{10, 6, 8}}, false, false},
		{[]Tally{{3, 0, 3}}, true, false},
		{[]Tally{{3, 0, 2}}, false, false},
		{[]Tally{{10, 9, 2}}, false, true},
		{[]Tally{{5, 0, 3}}, false, false},
		{[]Tally{{5, 0, 3}, {5, 1, 4}}, true, false}, // neither alone, both together
		{[]Tally{{5, 0, 5}, {5, 5, 0}}, false, false},
	} {
		if b, w := Better(tt.tasks...), Worse(tt.tasks...); b != tt.better || w != tt.worse {
			t.Errorf("%v: better %v, worse %v", tt.tasks, b, w)
		}
	}
}

// TestSeen: how often a trial finds the gain that is there comes out as it
// does when one runs the trial many times.
func TestSeen(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, tt := range []struct {
		runs int
		a, b float64
		want float64
	}{
		{10, 0.6, 0.8, 0.130},
		{20, 0.5, 0.9, 0.838},
		{10, 0, 0.5, 0.828},
		{10, 0.6, 0.6, 0.021},
		{3, 0, 1, 1},
	} {
		got := Seen(tt.runs, tt.a, tt.b)
		if math.Abs(got-tt.want) > 0.001 {
			t.Errorf("%d runs, %v to %v: %.4f, want %.3f", tt.runs, tt.a, tt.b, got, tt.want)
		}
		const trials = 4000
		found := 0
		for range trials {
			task := Tally{Runs: tt.runs}
			for range tt.runs {
				if r.Float64() < tt.a {
					task.A++
				}
				if r.Float64() < tt.b {
					task.B++
				}
			}
			if Better(task) {
				found++
			}
		}
		if ran := float64(found) / trials; math.Abs(ran-got) > 0.03 {
			t.Errorf("%d runs, %v to %v: found in %.3f of the trials, counted %.3f", tt.runs, tt.a, tt.b, ran, got)
		}
	}
}

// TestSeenSame: whatever a model gets right, a change that changes nothing
// is taken for a gain no more than 1 time in 20.
func TestSeenSame(t *testing.T) {
	for _, runs := range []int{3, 5, 10, 20, 40} {
		for p := 0.0; p <= 1; p += 0.1 {
			if s := Seen(runs, p, p); s > 0.05 {
				t.Errorf("%d runs at %.1f: %.4f", runs, p, s)
			}
		}
	}
}

func TestRuns(t *testing.T) {
	for _, tt := range []struct {
		a, b float64
		want int
	}{{0, 0.5, 10}, {0.5, 0.9, 20}, {0.6, 0.8, 80}, {0.5, 0.6, 0}, {0, 1, 3}} {
		if got := Runs(tt.a, tt.b); got != tt.want {
			t.Errorf("%v to %v: %d runs, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
