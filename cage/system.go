package cage

import (
	"errors"
	"runtime"
)

// System is what starts programs in cages.
type System struct {
	// Name is what the program in there gets to know of it (shellenv.Sandbox): seatbelt.
	Name string
	// Err, if not nil, is why there are none.
	Err error
	// Args is what stands before a command for it to run by p. An error: p comes to more than the system is to be
	// given.
	Args func(p *Plan) ([]string, error)

	bare func(path string) []string // Bare's
}

// ErrNone: kcodex has no cage for this system. Nothing is wrong, and there is nothing that could be done about it; if
// Err is anything else, there should be one.
var ErrNone = errors.New("kcodex has no sandbox on " + runtime.GOOS)

// Here is this machine's. It is tried out the first time, and that takes as long as one command: whether there can be a
// cage here is not to be told from a version or a variable, for who is in one already cannot make another.
func Here() System { return here() }
