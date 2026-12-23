package threadstore

// SetDeleteStep makes f called after each step of Local.Delete (Lesson
// 44), until the test is done.
func SetDeleteStep(f func(step string) error) (restore func()) {
	old := deleteStep
	deleteStep = f
	return func() { deleteStep = old }
}
