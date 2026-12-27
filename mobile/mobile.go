//go:build android || linux

// Package mobile is the engine as the Android app sees it. gomobile translates
// it, so it uses simple types only.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"strings"

	"golang.zx2c4.com/wireguard/tun"

	"github.com/jehadbaeth/sovmesh/engine"
)

// Phone is what the app provides.
type Phone interface {
	// OpenTun opens the VPN interface with this address and returns its file
	// descriptor, which then belongs to the engine. Negative means failure.
	// dns is the server for all names, unless Servers is empty. routes are other
	// networks for it, separated by spaces. If 0.0.0.0/0 is among them, IPv6 has
	// to be blocked, or it would go past home.
	OpenTun(address string, prefix, mtu int, dns, routes string) int
	// Reopen has to stop and start the engine, because the routes have changed.
	Reopen()
	// Got tells that a file has arrived.
	Got()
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

type Mesh struct {
	c *engine.Client
	p Phone
}

func New(dir string, p Phone) *Mesh {
	_ = engine.OpenBook(dir)
	m := &Mesh{p: p, c: engine.NewClient(dir, engine.System{
		Saving: true,
		About: func() engine.About {
			return engine.About{Host: p.Name(), OS: p.System(), Kind: "android", Version: engine.Version}
		},
		Open: func(id byte, r engine.Routes) (tun.Device, error) {
			var routes []string
			if r.Internet {
				routes = append(routes, "0.0.0.0/0")
			}
			for _, h := range r.Home {
				routes = append(routes, h.String())
			}
			fd := p.OpenTun(engine.MeshIP(id).String(), 24, engine.MTU, engine.NameServer.String(), strings.Join(routes, " "))
			if fd < 0 {
				return nil, errors.New("Android did not open the VPN interface")
			}
			return engine.TunFromFD(fd)
		},
		Reopen: p.Reopen,
		Got:    p.Got,
		Prepare: func(fd uintptr) error {
			if !p.Protect(int(fd)) { // harmless while no VPN runs
				engine.Note("android", "a socket could not be kept out of the VPN")
			}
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
	go m.c.WatchUpdates()
	return m
}

// FetchUpdate gets the newest version of this app and returns where the file is.
// It is signed by the project twice: in the list of the release, and as an app.
func (m *Mesh) FetchUpdate() (string, error) {
	return m.c.FetchUpdate(func(v string) string { return "sovmesh-" + v + "-android.apk" })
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

// Ask is one command of the service, such as "POST", "/add", the name and the
// PIN. Some block for up to 12 s.
func (m *Mesh) Ask(method, path, body, pin string) (string, error) {
	return m.c.Ask(method, path, body, pin)
}

// FilePath is where a received file lies. The app copies it and then asks
// DELETE /files/ID.
func (m *Mesh) FilePath(id string) (string, error) { return m.c.FilePath(id) }

// Transfer is one file on its way out.
type Transfer struct {
	run  func() error
	stop context.CancelFunc
}

// Send prepares the sending of an open file, whose descriptor then belongs to the
// engine. It must be a real file, not a pipe.
func (m *Mesh) Send(to, name string, size, mtime int64, fd int) *Transfer {
	ctx, stop := context.WithCancel(context.Background())
	return &Transfer{func() error {
		defer stop()
		return m.c.SendFile(ctx, engine.Sending{To: to, Name: name, Size: size, MTime: mtime}, os.NewFile(uintptr(fd), name))
	}, stop}
}

// Run blocks until the file has arrived, or until that is hopeless.
func (t *Transfer) Run() error { return t.run() }
func (t *Transfer) Stop()      { t.stop() }

// Reception waits for the invitation that a phone hands over, see engine/reception.go.
type Reception struct{ r *engine.Reception }

// Receive starts that. Text is for the QR code, and Next blocks until the
// invitation is there or Close is called.
func (m *Mesh) Receive() (*Reception, error) {
	var own []netip.Addr
	for _, s := range strings.Fields(m.p.Addresses()) {
		if a, err := netip.ParseAddr(s); err == nil {
			own = append(own, a.Unmap())
		}
	}
	r, err := engine.NewReception(own)
	if err != nil {
		return nil, err
	}
	return &Reception{r}, nil
}

func (r *Reception) Text() string          { return r.r.Text() }
func (r *Reception) Next() (string, error) { return r.r.Wait() }
func (r *Reception) Close()                { r.r.Close() }

// HandOver gives an invitation to the television whose code was scanned. It
// blocks for up to 5 s.
func (m *Mesh) HandOver(tv, invitation string) error {
	return engine.HandOver(tv, invitation, func(fd uintptr) error {
		m.p.Protect(int(fd)) // the home network, not a tunnel
		return nil
	})
}

func LooksLikeReception(s string) bool { return engine.LooksLikeReception(s) }

// LooksLikeCode helps the app to pick a code out of the clipboard or a QR code.
func LooksLikeCode(s string) bool { return engine.LooksLikeCode(s) }
