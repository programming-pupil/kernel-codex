package cage

// Bare is for a program of kcodex's own that needs nothing but the two pipes it was started with, as the one that runs
// the model's scripts does (Lesson 74): what stands before path and its arguments for it to run so. It reads no file,
// starts nothing and reaches nobody, whatever the script in it finds. nil: there is no cage here, and it runs without.
//
// That a script has no way to a file is for the language it is in to see to, and it does. This is for the day that it
// does not.
func Bare(path string) []string {
	if here := Here(); here.Err == nil && here.bare != nil {
		return here.bare(path)
	}
	return nil
}
