//go:build !(darwin || (linux && (386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x)))

package tty

import "os"

// Discard throws nothing away here.
func Discard(*os.File) error { return nil }

// Foreground says yes here.
func Foreground(*os.File) bool { return true }
