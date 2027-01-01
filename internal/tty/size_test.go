package tty

import (
	"os"
	"testing"
)

// A file is no terminal: its width is not known. Lesson 110.
func TestWidthOfAFile(t *testing.T) {
	f, err := os.Create(t.TempDir() + "/f")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n := Width(f); n != 0 {
		t.Errorf("Width = %d", n)
	}
}
