package trial

import (
	"math"
	"math/big"
)

// Lesson 79: what luck alone does. Write each reply on a card, good or not.
// If the two versions are the same, it is chance which of them a card came
// from: shuffle the cards of a task, deal half to A and half to B, and that
// is as likely as what was seen. So count the deals that give B a lead as
// big as the one it had. If one deal in three does, the lead says nothing.
// If one in a hundred does, it was hardly the shuffle.
//
// There is nothing here to look up in a table, and nothing to assume about
// how often the model gets it right.

// Tally is how one task went: Runs tries of each version, of which A and B
// were good.
type Tally struct{ Runs, A, B int }

// rare is how seldom luck may give such a lead for it to be taken for more:
// 1 time in 20. That is a habit people have, not a law; it means that of
// twenty changes that change nothing, one will look like a gain.
var rare = big.NewRat(1, 20)

// Luck is how likely the shuffle alone gives B a lead over A as big as in
// these tasks together, or bigger. The cards of one task are never dealt to
// another: that one is harder than the next is no luck.
func Luck(ts ...Tally) *big.Rat {
	ways := []*big.Int{big.NewInt(1)} // ways[x]: the deals that give B x good ones
	b := 0
	for _, t := range ts {
		b += t.B
		ways = both(ways, deals(t.Runs, t.A+t.B))
	}
	all, asBig := new(big.Int), new(big.Int)
	for x, w := range ways {
		all.Add(all, w)
		if x >= b {
			asBig.Add(asBig, w)
		}
	}
	return new(big.Rat).SetFrac(asBig, all)
}

// deals counts, for each x, the ways to deal runs cards of 2*runs to B so
// that x of the good ones are among them.
func deals(runs, good int) []*big.Int {
	ways := make([]*big.Int, runs+1)
	for x := range ways {
		ways[x] = new(big.Int)
		if x <= good && runs-x <= 2*runs-good {
			ways[x].Binomial(int64(good), int64(x))
			ways[x].Mul(ways[x], new(big.Int).Binomial(int64(2*runs-good), int64(runs-x)))
		}
	}
	return ways
}

// both counts the ways of two tasks together: x good ones in the one and y
// in the other are x+y.
func both(p, q []*big.Int) []*big.Int {
	sum := make([]*big.Int, len(p)+len(q)-1)
	for i := range sum {
		sum[i] = new(big.Int)
	}
	for x, v := range p {
		for y, w := range q {
			sum[x+y].Add(sum[x+y], new(big.Int).Mul(v, w))
		}
	}
	return sum
}

// Better reports whether B's lead is more than luck gives 1 time in 20.
func Better(ts ...Tally) bool { return Luck(ts...).Cmp(rare) <= 0 }

// Worse is Better of A.
func Worse(ts ...Tally) bool {
	other := make([]Tally, len(ts))
	for i, t := range ts {
		other[i] = Tally{t.Runs, t.B, t.A}
	}
	return Better(other...)
}

// Seen is how likely a trial with so many runs of each version is to find B
// better, when A is good with likelihood a and B with b. It is what to ask
// before a trial: one that finds nothing where there was little chance to
// find anything says nothing. With a and b the same, it is how often a
// change that changes nothing is taken for a gain.
func Seen(runs int, a, b float64) float64 {
	pa, pb := likely(runs, a), likely(runs, b)
	seen := 0.0
	for good := range 2*runs + 1 {
		// Of so many good ones, B needs this many for its lead to be rare.
		ways, all := deals(runs, good), new(big.Int)
		for _, w := range ways {
			all.Add(all, w)
		}
		asBig := new(big.Int)
		for x := min(runs, good); x >= max(0, good-runs); x-- {
			asBig.Add(asBig, ways[x])
			if new(big.Rat).SetFrac(asBig, all).Cmp(rare) > 0 {
				break
			}
			seen += pa[good-x] * pb[x]
		}
	}
	return seen
}

// likely is how likely each count of good ones is, in so many runs.
func likely(runs int, p float64) []float64 {
	out := make([]float64, runs+1)
	for x := range out {
		c, _ := new(big.Float).SetInt(new(big.Int).Binomial(int64(runs), int64(x))).Float64()
		out[x] = c * math.Pow(p, float64(x)) * math.Pow(1-p, float64(runs-x))
	}
	return out
}

// Enough is how likely a trial should be to see the gain it looks for: 4
// times in 5. The rest is what one agrees to miss.
const Enough = 0.8

// Steps are the numbers of runs Runs picks from.
var Steps = []int{3, 5, 8, 10, 15, 20, 30, 40, 50, 60, 80, 100, 150, 200}

// Runs is how many runs of each version it takes to see a gain from a to b,
// 4 times in 5; 0: more than 200.
func Runs(a, b float64) int {
	for _, n := range Steps {
		if Seen(n, a, b) >= Enough {
			return n
		}
	}
	return 0
}

// Least is the smallest rate, in steps of a tenth, at which B is seen to be
// better than an A that is good with likelihood a, 4 times in 5; 0: none is.
func Least(runs int, a float64) float64 {
	for tenth := 1; tenth <= 10; tenth++ {
		if b := float64(tenth) / 10; b > a && Seen(runs, a, b) >= Enough {
			return b
		}
	}
	return 0
}
