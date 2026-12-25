package engine

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

// A device that may manage the mesh also has to send a PIN each time, so that a
// phone somebody else holds, or a copied key, is not enough. The hub checks it
// and counts wrong ones. The person at the hub needs no PIN.

type pinHash struct {
	Salt []byte `json:"salt"`
	Hash []byte `json:"hash"`
}

const (
	pinTries  = 5 // wrong ones until the device has to wait
	pinWait   = 15 * time.Minute
	pinWaitTo = 24 * time.Hour
	pinHeader = "Mesh-Pin"
)

func hashPin(pin string, salt []byte) []byte {
	return argon2.IDKey([]byte(pin), salt, 3, 32<<10, 1, 32)
}

func goodPin(pin string) error {
	if len(pin) < 6 || len(pin) > 12 || strings.Trim(pin, "0123456789") != "" {
		return errors.New("a PIN has 6 to 12 digits")
	}
	step := int(pin[1]) - int(pin[0])
	for i := 1; i < len(pin); i++ {
		if int(pin[i])-int(pin[i-1]) != step || step < -1 || step > 1 {
			return nil
		}
	}
	return errors.New("this PIN is too easy to guess")
}

// setPin stores a new PIN and forgives all wrong tries. An empty one takes the
// PIN away, and then no device can manage the mesh from afar.
func (d *daemon) setPin(pin string) error {
	var p *pinHash
	if pin != "" {
		if err := goodPin(pin); err != nil {
			return err
		}
		p = &pinHash{Salt: make([]byte, 16)}
		if _, err := rand.Read(p.Salt); err != nil {
			return err
		}
		p.Hash = hashPin(pin, p.Salt)
	}
	d.mu.Lock()
	h := d.hub
	d.mu.Unlock()
	if h == nil {
		return errors.New("the PIN can only be set on the hub")
	}
	h.mu.Lock() // first, see the lock order in AGENTS.md
	defer h.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Pin, c.Devices = p, slices.Clone(c.Devices)
	for i := range c.Devices {
		c.Devices[i].Wrong, c.Devices[i].Locked = 0, time.Time{}
	}
	if err := d.save(c); err != nil {
		return err
	}
	h.pinSet = p != nil
	return nil
}

// checkPin tells whether device id has sent the right PIN. Each try is counted
// on disk before it is checked, so neither a restart nor many at once help.
func (d *daemon) checkPin(id byte, pin string) error {
	d.pinning.Lock()
	defer d.pinning.Unlock()
	note := func(change func(v *Device)) (*pinHash, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		c := d.conf
		c.Devices = slices.Clone(c.Devices)
		i := slices.IndexFunc(c.Devices, func(v Device) bool { return v.ID == id })
		if i < 0 || c.Pin == nil {
			return nil, errors.New("there is no PIN yet. Set one on the hub: sudo mesh pin")
		}
		if left := time.Until(c.Devices[i].Locked); left > 0 && change == nil {
			return nil, fmt.Errorf("too many wrong PINs, please try again in %d minutes", max(1, int((left+59*time.Second)/time.Minute)))
		}
		if change == nil {
			return c.Pin, nil
		}
		change(&c.Devices[i])
		return c.Pin, d.save(c)
	}
	if _, err := note(nil); err != nil {
		return err
	}
	if pin == "" {
		return errors.New("this needs the PIN. If you were not asked for one, please update homemesh on this device")
	}
	wrong := 0
	p, err := note(func(v *Device) {
		v.Wrong++
		if wrong = v.Wrong; wrong%pinTries == 0 { // longer each time
			v.Locked = time.Now().Add(min(pinWait<<min(wrong/pinTries-1, 10), pinWaitTo)).Round(time.Second)
		}
	})
	if err != nil {
		return err
	}
	if len(pin) <= 12 && subtle.ConstantTimeCompare(hashPin(pin, p.Salt), p.Hash) == 1 {
		_, err := note(func(v *Device) { v.Wrong, v.Locked = 0, time.Time{} })
		return err
	}
	if left := pinTries - wrong%pinTries; left < pinTries {
		return fmt.Errorf("wrong PIN, %d more before a pause", left)
	}
	_, err = note(nil)
	return err
}
