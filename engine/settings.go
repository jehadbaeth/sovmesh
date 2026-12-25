package engine

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
)

// settings belong to this computer, not to its role in the mesh.
type settings struct {
	Managers []uint32 `json:"managers,omitempty"` // users who may change things without root
	Off      bool     `json:"off,omitempty"`
}

func (d *daemon) loadSettings() error {
	b, err := os.ReadFile(d.file("settings.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &d.set)
}

// changeSettings stores a new version of the settings. Callers hold d.mu.
func (d *daemon) changeSettings(s settings) error {
	if err := writeFile(d.file("settings.json"), s); err != nil {
		return err
	}
	d.set = s
	return nil
}

// allowed: root, and the user the service itself runs as.
func allowed(caller, service uint32) bool { return caller == 0 || caller == service }

func (d *daemon) mayManage(uid uint32) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return allowed(uid, uint32(os.Getuid())) || slices.Contains(d.set.Managers, uid)
}

// allow lets one user manage the mesh from now on, or takes that back.
func (d *daemon) allow(uid uint32, yes bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.set
	s.Managers = slices.DeleteFunc(slices.Clone(s.Managers), func(u uint32) bool { return u == uid })
	if yes {
		s.Managers = append(s.Managers, uid)
	}
	return d.changeSettings(s)
}

// turn switches the connection of a device on or off. It stays that way after a
// restart. The hub has to stay on, the others need it.
func (d *daemon) turn(on bool) error {
	d.mu.Lock()
	if d.hub != nil {
		d.mu.Unlock()
		return errors.New("this computer is the hub, the other devices need it")
	}
	if d.busy {
		d.mu.Unlock()
		return errors.New("busy, please try again")
	}
	s := d.set
	s.Off = !on
	if err := d.changeSettings(s); err != nil {
		d.mu.Unlock()
		return err
	}
	n := d.node
	if !on {
		d.node = nil
		d.mu.Unlock()
		if n != nil {
			n.stop()
		}
		return nil
	}
	defer d.mu.Unlock()
	if n != nil {
		return nil
	}
	b, err := os.ReadFile(d.file("node.json"))
	if err != nil {
		return errors.New("this computer is not in a mesh yet")
	}
	var st nodeState
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	return d.startNode(st)
}
