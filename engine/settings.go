package engine

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
)

// settings belong to this computer, not to its role in the mesh.
type settings struct {
	Managers []uint32 `json:"managers,omitempty"` // users who may change things without root
	Users    []string `json:"users,omitempty"`    // the same on Windows, where users have no numbers
	Use      Use      `json:"use,omitzero"`
	Off      bool     `json:"off,omitempty"`
	// Web pages on this computer. The hub has the same in its own settings.
	HideServices bool   `json:"hide_services,omitempty"`
	Updates      string `json:"updates,omitempty"` // see update.go, empty: tell
	SeenVersion  string `json:"seen_version,omitempty"`
}

// caller is who sent a command over the local socket: the number of a user, or
// on Windows the SID. Root may do everything.
type caller struct {
	id   string
	root bool
}

var goodUser = regexp.MustCompile(`^([0-9]{1,10}|S-1-[0-9-]{3,180})$`)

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

func (d *daemon) mayManage(c caller) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	nr, err := strconv.ParseUint(c.id, 10, 32)
	return c.root || err == nil && slices.Contains(d.set.Managers, uint32(nr)) || slices.Contains(d.set.Users, c.id)
}

// allow lets one user manage the mesh from now on, or takes that back.
func (d *daemon) allow(id string, yes bool) error {
	if !goodUser.MatchString(id) {
		return errors.New("bad user number")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.set
	if nr, err := strconv.ParseUint(id, 10, 32); err == nil {
		s.Managers = slices.DeleteFunc(slices.Clone(s.Managers), func(u uint32) bool { return u == uint32(nr) })
		if yes {
			s.Managers = append(s.Managers, uint32(nr))
		}
		return d.changeSettings(s)
	}
	s.Users = slices.DeleteFunc(slices.Clone(s.Users), func(u string) bool { return u == id })
	if yes {
		s.Users = append(s.Users, id)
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
	if d.busy || !d.starting.IsZero() {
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
	d.mu.Unlock()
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
	return d.startSoon(st)
}
