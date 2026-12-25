package engine

import "syscall"

// bindIface keeps the outer sockets on one network interface.
func bindIface(name string) func(uintptr) error {
	return func(fd uintptr) error {
		return syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, name)
	}
}
