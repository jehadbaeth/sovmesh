package engine

import (
	"os"
	"path/filepath"
	"syscall"
)

// BlockEarly closes everything before the computer gets a network, if its
// internet goes through home. The service then opens the way through the mesh.
func BlockEarly(dir string) error {
	d := &daemon{dir: dir}
	if _, err := os.Stat(filepath.Join(dir, "node.json")); err != nil {
		return nil // not a device of a mesh
	}
	if err := d.loadSettings(); err != nil {
		return err
	}
	if !d.set.Use.Internet || d.set.Off {
		return nil
	}
	return block("mesh0", 0)
}

// sameOwner gives a new file to the owner of the old one.
func sameOwner(path string, old os.FileInfo) error {
	if s, ok := old.Sys().(*syscall.Stat_t); ok {
		return os.Chown(path, int(s.Uid), int(s.Gid))
	}
	return nil
}
