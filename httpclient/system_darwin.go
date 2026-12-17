package httpclient

import "syscall"

func osName() string { return "macOS" }

// osVersion is the macOS version, "26.5", not the kernel's.
func osVersion() string {
	v, _ := syscall.Sysctl("kern.osproductversion")
	return v
}
