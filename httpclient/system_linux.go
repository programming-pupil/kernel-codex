package httpclient

import "syscall"

func osName() string { return "Linux" }

// osVersion is the kernel's release, as uname -r prints it.
func osVersion() string {
	var u syscall.Utsname
	if syscall.Uname(&u) != nil {
		return ""
	}
	b := make([]byte, 0, len(u.Release))
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}
