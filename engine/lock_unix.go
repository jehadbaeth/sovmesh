//go:build !windows

package engine

import (
	"errors"
	"os"
	"syscall"
)

// lockFile makes sure that only one program at a time does something. The system
// lets go of it when that program ends, however that happens.
func lockFile(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another update is running")
	}
	return func() { f.Close() }, nil
}
