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

	"github.com/jehadbaeth/homemesh/engine"
)

// Phone is what the app provides.
type Phone interface {
	// OpenTun opens the VPN interface with this address and returns its file
	// descriptor, which then belongs to the engine. Negative means failure.
	OpenTun(address string, prefix, mtu int) int
	// Protect keeps a socket out of every VPN.
	Protect(fd int) bool
	// Addresses returns the phone's own IP addresses, separated by spaces.
	// Android does not let programs read them directly.
	Addresses() string
}

type Mesh struct{ c *engine.Client }

func New(dir string, p Phone) *Mesh {
	return &Mesh{engine.NewClient(dir, engine.System{
		Saving: true,
		Tun: func(id byte) (tun.Device, error) {
			fd := p.OpenTun(engine.MeshIP(id).String(), 24, engine.MTU)
			if fd < 0 {
				return nil, errors.New("Android did not open the VPN interface")
			}
			return engine.TunFromFD(fd)
		},
		Prepare: func(fd uintptr) error {
			p.Protect(int(fd)) // fails while no VPN runs, which is harmless then
			return nil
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

// LooksLikeCode helps the app to pick a code out of the clipboard or a QR code.
func LooksLikeCode(s string) bool { return engine.LooksLikeCode(s) }
