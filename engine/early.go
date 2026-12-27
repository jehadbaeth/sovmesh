//go:build linux || windows

package engine

import "os"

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
