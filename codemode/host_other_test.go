//go:build !unix

package codemode

func running(int) bool { return false }
