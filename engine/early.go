//go:build linux || windows || darwin

package engine

import (
	"os"
	"path/filepath"
)

// OpenUp is for a service that does not run any more: it switches off the
// internet through home, and removes the block that the service has left.
func OpenUp(dir string) error {
	d := &daemon{dir: dir}
	if err := d.loadSettings(); err != nil {
		return err
	}
	if d.set.Use.Internet {
		d.set.Use.Internet = false
		path := d.file("settings.json")
		i, err := os.Stat(path)
		if err != nil {
			return err
		}
		if err := writeFile(path, d.set); err != nil {
			return err
		}
		if err := sameOwner(path, i); err != nil {
			return err
		}
	}
	ReleaseMesh()
	return nil
}

func blockEarly(dir string, block func() error) error {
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
	return block()
}
