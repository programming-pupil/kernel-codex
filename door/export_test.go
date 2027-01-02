package door

import "os"

// Listed has f told of each folder that is listed for second names, or by Find, until done is called.
func Listed(f func(dir string)) (done func()) {
	openDir = func(dir string) (*os.File, error) {
		f(dir)
		return os.Open(dir)
	}
	readDir = func(dir string) ([]os.DirEntry, error) {
		f(dir)
		return os.ReadDir(dir)
	}
	return func() { readDir, openDir = os.ReadDir, os.Open }
}
