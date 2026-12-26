package engine

import (
	"errors"
	"fmt"
	"log"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"time"
)

// A device may send its internet traffic through home, and reach the home
// network from elsewhere. The hub offers both, see gateway.go, and each device
// decides for itself.

// Use is what a person wants on this device.
type Use struct {
	Internet bool `json:"internet,omitempty"`
	Home     bool `json:"home,omitempty"`
}

// Routes is what the system has to send into the mesh, besides the mesh itself.
type Routes struct {
	Internet bool // all other traffic. IPv6 has to be stopped then, or it would go past home
	Home     []netip.Prefix
}

func (r Routes) equal(o Routes) bool {
	return r.Internet == o.Internet && slices.Equal(r.Home, o.Home)
}

// routesWanted leaves out a home network that we are in right now.
func routesWanted(u Use, s Share, own, hub []netip.AddrPort, public, at netip.AddrPort) (r Routes) {
	r.Internet = u.Internet && s.Internet
	if !u.Home {
		return
	}
	for _, p := range s.Home {
		if !atHome(p, own, hub, public, at) {
			r.Home = append(r.Home, p)
		}
	}
	return
}

// atHome tells whether we are in the hub's network, and not in another one that
// happens to use the same addresses, as many do.
// at is where the hub answers now. Our own packets always take the usual way, so
// an answer from inside the network is a proof.
func atHome(p netip.Prefix, own, hub []netip.AddrPort, public, at netip.AddrPort) bool {
	if !slices.ContainsFunc(own, func(a netip.AddrPort) bool { return p.Contains(a.Addr()) }) {
		return false
	}
	if at.IsValid() && p.Contains(at.Addr()) {
		return true
	}
	return slices.ContainsFunc(hub, func(h netip.AddrPort) bool {
		if h.Addr().Is4() {
			return !h.Addr().IsPrivate() && public.IsValid() && h.Addr() == public.Addr()
		}
		n, err := h.Addr().Prefix(64)
		return err == nil && slices.ContainsFunc(own, func(a netip.AddrPort) bool { return n.Contains(a.Addr()) })
	})
}

// routesLoop keeps the routes right when the person, the hub or the network
// changes something.
func (n *node) routesLoop() {
	for {
		locals := n.locals()
		k, _ := keyHex(n.st.HubKey) // never changes
		at, _ := netip.ParseAddrPort(n.endpoints()[k])
		n.mu.Lock()
		if !n.hubOK() {
			at = netip.AddrPort{}
		}
		want := routesWanted(n.use, n.st.Share, locals, n.st.HubAddrs, n.public, at)
		same := want.equal(n.routes)
		n.mu.Unlock()
		if !same {
			n.reroute(want)
		}
		t := time.NewTimer(3 * time.Second)
		if n.saver {
			t.Reset(20 * time.Second)
		}
		select {
		case <-n.reuse:
		case <-t.C:
		case <-n.done:
			t.Stop()
			if n.setRoutes != nil {
				_ = n.setRoutes(Routes{})
			}
			return
		}
		t.Stop()
	}
}

func (n *node) reroute(want Routes) {
	log.Printf("through home now: internet %v, networks %v", want.Internet, want.Home)
	if n.reopen != nil { // on Android the routes belong to the interface
		n.mu.Lock()
		n.routes = want // or we would ask again until the app has done it
		n.mu.Unlock()
		n.reopen()
		return
	}
	n.allow(want)
	err := errors.New("this system cannot do that yet")
	if n.setRoutes != nil {
		err = n.setRoutes(want)
	}
	if err != nil {
		log.Print("the routes could not be set: ", err)
		_ = n.setRoutesAny(Routes{})
		n.allow(Routes{})
	}
	n.mu.Lock()
	n.routes = want
	if n.routeProblem = ""; err != nil {
		n.routeProblem = err.Error()
	}
	n.mu.Unlock()
}

func (n *node) setRoutesAny(r Routes) error {
	if n.setRoutes == nil {
		return nil
	}
	return n.setRoutes(r)
}

// allow tells WireGuard and the router which packets may come from the hub.
func (n *node) allow(r Routes) {
	hk, _ := keyHex(n.st.HubKey)
	n.mu.Lock()
	var to []netip.AddrPort
	for _, a := range n.st.HubAddrs {
		to = append(to, a)
	}
	n.mu.Unlock()
	n.route.hubAt.Store(&to)
	if err := n.dev.IpcSet("public_key=" + hk + "\nupdate_only=true\nreplace_allowed_ips=true\n" + n.allowedIPs(r)); err != nil {
		log.Print("routes: ", err)
	}
	n.route.outside.Store(r.Internet || len(r.Home) > 0)
	n.route.no6.Store(r.Internet)
}

func (n *node) allowedIPs(r Routes) string {
	s := fmt.Sprintf("allowed_ip=10.%d.0.0/24\nallowed_ip=%s/32\n", netMesh, ctlIP(HubID))
	if r.Internet {
		s += "allowed_ip=0.0.0.0/0\n"
	}
	for _, p := range r.Home {
		s += "allowed_ip=" + p.String() + "\n"
	}
	return s
}

// setUse is "internet on" and so on, on this device.
func (d *daemon) setUse(text string) error {
	f := strings.Fields(text)
	if len(f) != 2 || f[0] != netInternet && f[0] != netHome || f[1] != "on" && f[1] != "off" {
		return errors.New("please say internet or home, and on or off")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hub != nil {
		return errors.New("this computer is at home already")
	}
	on := f[1] == "on"
	if on && f[0] == netInternet && runtime.GOOS == "windows" {
		return errors.New("on Windows this does not work yet, because it could not be made safe. Reaching the home network works")
	}
	s := d.set
	if f[0] == netInternet {
		s.Use.Internet = on
	} else {
		s.Use.Home = on
	}
	if n := d.node; n != nil {
		n.mu.Lock()
		offered := n.st.Share
		if on && (f[0] == netInternet && !offered.Internet || f[0] == netHome && len(offered.Home) == 0) {
			n.mu.Unlock()
			return fmt.Errorf("the hub does not offer this. Allow it there once: sudo mesh share %s on", f[0])
		}
		n.use = s.Use
		n.mu.Unlock()
		defer poke(n.reuse)
	}
	return d.changeSettings(s)
}
