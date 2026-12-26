//go:build android || linux

// Package mobile is the engine as the Android app sees it. gomobile translates
// it, so it uses simple types only.
package mobile

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	"golang.zx2c4.com/wireguard/tun"

	"github.com/jehadbaeth/sovmesh/engine"
)

// Phone is what the app provides.
type Phone interface {
	// OpenTun opens the VPN interface with this address and returns its file
	// descriptor, which then belongs to the engine. Negative means failure.
	// dns is the server for all names, unless Servers is empty.
	OpenTun(address string, prefix, mtu int, dns string) int
	// Protect keeps a socket out of every VPN.
	Protect(fd int) bool
	// Addresses returns the phone's own IP addresses, separated by spaces.
	// Android does not let programs read them directly.
	Addresses() string
	// Servers returns the DNS servers of the network in use, separated by spaces.
	Servers() string
	// Name and System are for people, such as "Galaxy S20" and "Android 13".
	Name() string
	System() string
}

type Mesh struct{ c *engine.Client }

func New(dir string, p Phone) *Mesh {
	_ = engine.OpenBook(dir)
	return &Mesh{engine.NewClient(dir, engine.System{
		Saving: true,
		About: func() engine.About {
			return engine.About{Host: p.Name(), OS: p.System(), Kind: "android", Version: engine.Version}
		},
		Tun: func(id byte) (tun.Device, error) {
			fd := p.OpenTun(engine.MeshIP(id).String(), 24, engine.MTU, engine.NameServer.String())
			if fd < 0 {
				return nil, errors.New("Android did not open the VPN interface")
			}
			return engine.TunFromFD(fd)
		},
		Prepare: func(fd uintptr) error {
			p.Protect(int(fd)) // fails while no VPN runs, which is harmless then
			return nil
		},
		DNS: func() (out []netip.AddrPort) {
			for _, s := range strings.Fields(p.Servers()) {
				if a, err := netip.ParseAddr(s); err == nil {
					out = append(out, netip.AddrPortFrom(a, 53))
				}
			}
			return
		},
		Addrs: func(port uint16) (out []netip.AddrPort) {
			for _, s := range strings.Fields(p.Addresses()) {
				if a, err := netip.ParseAddr(s); err == nil && engine.UsefulAddr(a) {
					out = append(out, netip.AddrPortFrom(a.Unmap(), port))
				}
			}
			return
		},
	})}
}

// Address is empty until the phone has joined a mesh.
func (m *Mesh) Address() string        { return m.c.Address() }
func (m *Mesh) Join(code string) error { return m.c.Join(code) }
func (m *Mesh) Start() error           { return m.c.Start() }
func (m *Mesh) Stop()                  { m.c.Stop() }
func (m *Mesh) Leave() error           { return m.c.Leave() }
func (m *Mesh) NetworkChanged()        { m.c.NetworkChanged() }

// Status is JSON, see engine.Status.
func (m *Mesh) Status() string {
	b, _ := json.Marshal(m.c.Status())
	return string(b)
}

// Log returns the newest lines of the logbook, and Note writes a line into it.
func (m *Mesh) Log(lines int) string   { return engine.Book(lines) }
func (m *Mesh) Note(area, text string) { engine.Note(area, text) }

// Ping returns the time to a device and back as JSON, see engine.Pong. It blocks
// for up to 3 s.
func (m *Mesh) Ping(to string) (string, error) {
	p, err := m.c.Ping(to)
	b, _ := json.Marshal(p)
	return string(b), err
}

// Add returns a one-time code for a new device. Like Remove and Rename it works
// only if the hub allows it to this phone, needs the PIN of the hub, and blocks
// for up to 12 s.
func (m *Mesh) Add(name, pin string) (string, error) { return m.c.Manage("add", name, pin) }
func (m *Mesh) Remove(name, pin string) error {
	_, err := m.c.Manage("remove", name, pin)
	return err
}
func (m *Mesh) Rename(old, name, pin string) error {
	_, err := m.c.Manage("rename", old+" "+name, pin)
	return err
}

// LooksLikeCode helps the app to pick a code out of the clipboard or a QR code.
func LooksLikeCode(s string) bool { return engine.LooksLikeCode(s) }
