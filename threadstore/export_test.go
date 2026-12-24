package threadstore

// SetDeleteStep makes f called after each step of Local.Delete (Lesson
// 44), until the test is done.
func SetDeleteStep(f func(step string) error) (restore func()) {
	old := deleteStep
	deleteStep = f
	return func() { deleteStep = old }
}

// SetForkStep makes f called after each step of Local.Fork (Lesson 45),
// until the test is done.
func SetForkStep(f func(step string) error) (restore func()) {
	old := forkStep
	forkStep = f
	return func() { forkStep = old }
}

// SetRollbackStep makes f called after each step of Local.Rollback
// (Lesson 46), until the test is done.
func SetRollbackStep(f func(step string) error) (restore func()) {
	old := rollbackStep
	rollbackStep = f
	return func() { rollbackStep = old }
}

// NewerFileID is newerFileID, the file id Local.Rollback gives the new
// file (Lesson 46).
var NewerFileID = newerFileID
