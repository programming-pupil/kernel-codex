//go:build !(darwin || (linux && (386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x)))

package tty

import "os"

// Discard throws nothing away here.
func Discard(*os.File) error { return nil }

// Width is not known here.
func Width(*os.File) int { return 0 }

// Foreground says yes here.
func Foreground(*os.File) bool { return true }
