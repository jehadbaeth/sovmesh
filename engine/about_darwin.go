package engine

import "golang.org/x/sys/unix"

func systemName() string {
	v, _ := unix.Sysctl("kern.osproductversion")
	return "macOS " + v
}
