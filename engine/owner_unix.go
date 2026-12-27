//go:build !windows

package engine

import (
	"os"
	"syscall"
)

// sameOwner gives a new file to the owner of the old one.
func sameOwner(path string, old os.FileInfo) error {
	if s, ok := old.Sys().(*syscall.Stat_t); ok {
		return os.Chown(path, int(s.Uid), int(s.Gid))
	}
	return nil
}
