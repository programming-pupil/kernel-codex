package cage

// Double has is say which paths have another that is called the same but for small and big letters, until done is called:
// few disks of a Mac tell them apart.
func Double(is func(path string) bool) (done func()) {
	was := double
	double = func(path string, _ map[string]bool) bool { return is(path) }
	return func() { double = was }
}
