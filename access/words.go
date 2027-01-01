package access

import "fmt"

// Barred is the error of what was asked for and is not to be had. Its words are for the model.
type Barred struct{ Verdict }

// Err is v as an error; nil if it is OK.
func (v Verdict) Err() error {
	if v.OK {
		return nil
	}
	return &Barred{v}
}

// What the model reads says three things: which file, which line says so, and whether anybody can be
// asked. Without the last it asks, or tries the next way in.
const (
	nobodyCan = " Nobody can be asked to let it through, and another way to the same file is not let through either. Do what you can without it, and say in your answer what you did not see or change, and why."
	somebody  = " Somebody has to agree to it."
)

func (b *Barred) Error() string { return b.Says() }

// Says is why not, in full sentences.
func (v Verdict) Says() string {
	if v.Final() {
		return v.Because() + "." + nobodyCan
	}
	return v.Because() + "." + somebody
}

// Because is the first half of it, which is as true for a person who reads it, without the full stop.
func (v Verdict) Because() string {
	done := map[Mode]string{Read: "read", Write: "written"}[v.What]
	switch {
	case v.Lost != "":
		return fmt.Sprintf("%s is not to be %s: nobody can tell where it leads (%s)", v.Path, done, v.Lost)
	case v.Nothing:
		return fmt.Sprintf("%s is not to be %s: no line of the permissions is about it, and what they do not name is shut", v.Path, done)
	case v.Kept != "":
		return fmt.Sprintf("%s is not to be %s like the rest: %s is kept, for what is in it has other programs run something", v.Path, done, v.Kept)
	}
	if v.Names > 1 && v.Line.Mode.Allows(v.What) {
		return fmt.Sprintf("%s is not to be %s like the rest: it is one file with %d names, and nobody can tell what else changes with it", v.Path, done, v.Names)
	}
	return fmt.Sprintf("%s is not to be %s: the permissions have %q", v.Path, done, v.Line.String())
}
