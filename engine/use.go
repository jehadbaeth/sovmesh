package engine

import (
	"context"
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
	Always   bool `json:"always,omitempty"` // Home also while we seem to be there
}

// Routes is what the system has to send into the mesh, besides the mesh itself.
type Routes struct {
	Internet bool // all other traffic. IPv6 has to be stopped then, or it would go past home
	Home     []netip.Prefix
	names    uint16 // port of localNames
	again    func() // prepares our open sockets again
}

func (r Routes) equal(o Routes) bool {
	return r.Internet == o.Internet && slices.Equal(r.Home, o.Home)
}

// routesWanted leaves out a home network that we are in right now. near is the
// proof for it, see closeToHub. All the rest can be faked by a foreign Wi-Fi.
func routesWanted(u Use, s Share, own, hub []netip.AddrPort, public, at netip.AddrPort, near bool) (r Routes) {
	r.Internet = u.Internet // also when the hub has stopped to offer it, or it would go past home in silence
	if !u.Home {
		return
	}
	for _, p := range s.Home {
		if goodHome(p) && (u.Always || !near || !atHome(p, own, hub, public, at)) {
			r.Home = append(r.Home, p)
		}
	}
	return
}

// goodHome keeps a hub that was taken over from claiming all traffic of a device
// that wants to reach only the home network.
func goodHome(p netip.Prefix) bool {
	return p.IsValid() && p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() >= 16 && p.Bits() < 32 &&
		!p.Overlaps(netip.PrefixFrom(netip.AddrFrom4([4]byte{10, netDirDst, 0, 0}), 14))
}

const notOffered = "home does not offer the internet any more, so there is none here. Allow it on the hub again, or switch it off on this device"

// problem tells a person why something they have switched on does not work.
// Callers hold n.mu.
func (n *node) problem() string {
	if n.routeProblem == "" && n.use.Internet && n.routes.Internet && !n.st.Share.Internet {
		return notOffered
	}
	return n.routeProblem
}

// atHome tells whether we are in the hub's network, and not in another one that
// happens to use the same addresses, as many do.
// at is where the hub answers now. Whoever runs the network can pass our packets
// on and use such an address too, so this is only a sign and not a proof.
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

const (
	nearHub  = 3 * time.Millisecond
	nearFor  = 90 * time.Second // a busy network at home must not move the routes to and fro
	nearNext = 15 * time.Second
)

// closeToHub is the proof that we are at home: an encrypted answer from the hub in
// so little time. Somebody elsewhere who passes our packets on cannot make the way
// shorter. A wrong no costs little, the traffic then takes the way through the hub.
// Only routesLoop calls it.
func (n *node) closeToHub(own []netip.AddrPort) bool {
	here := fmt.Sprint(own)
	if here != n.nearWhere { // another network, so a new proof
		if n.nearWhere != "" {
			n.nearAt = time.Time{}
		}
		n.nearWhere, n.nearAsked = here, time.Time{}
	}
	near := time.Since(n.nearAt) < nearFor
	if near && time.Since(n.nearAt) < nearFor/2 || time.Since(n.nearAsked) < nearNext {
		return near
	}
	n.nearAsked = time.Now()
	best := time.Hour
	for range 8 {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		start := time.Now()
		c, err := n.ctl.DialContext(ctx, "tcp4", ctlIP(HubID).String()+":80")
		took := time.Since(start)
		cancel()
		if err != nil {
			continue
		}
		c.Close()
		if best = min(best, took); best < nearHub {
			if !near {
				log.Printf("at home: the hub answers in %s", best.Round(10*time.Microsecond))
			}
			n.nearAt = time.Now()
			return true
		}
	}
	detail("routes", "this looks like home, but the hub needs %s to answer", best)
	return near
}

// routesLoop keeps the routes right when the person, the hub or the network
// changes something.
func (n *node) routesLoop() {
	if n.setRoutes != nil { // rules can be left from a crash
		n.mu.Lock()
		none := !n.use.Internet && !n.use.Home
		n.mu.Unlock()
		if none {
			_ = n.setRoutes(Routes{})
		}
	}
	var tried time.Time
	for {
		locals := n.locals()
		k, _ := keyHex(n.st.HubKey) // never changes
		at, _ := netip.ParseAddrPort(n.endpoints()[k])
		n.mu.Lock()
		seems := n.hubOK() && !routesWanted(n.use, n.st.Share, locals, n.st.HubAddrs, n.public, at, true).equal(routesWanted(n.use, n.st.Share, locals, n.st.HubAddrs, n.public, at, false))
		n.mu.Unlock()
		near := seems && n.closeToHub(locals)
		n.mu.Lock()
		want := routesWanted(n.use, n.st.Share, locals, n.st.HubAddrs, n.public, at, near)
		if !n.hubOK() && n.use.Home { // we cannot know whether we are at home, so nothing changes
			want.Home = n.routes.Home
		}
		if time.Now().Before(n.pausedUntil) {
			want.Internet = false
		}
		around := want.Internet || n.routes.Internet
		same, failed := want.equal(n.routes), n.routeProblem != ""
		n.mu.Unlock()
		if around && n.setRoutes != nil && runtime.GOOS != "linux" {
			n.bind.Again() // the best network card may be another one now
		}
		if same && want.Internet && n.setRoutes != nil {
			if failed {
				same = time.Since(tried) < 30*time.Second
			} else if !stillBlocked() {
				log.Print("another program has removed the block, setting it again")
				same = false
			}
		}
		if !same {
			tried = time.Now()
		}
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
				_ = n.serveNames(&Routes{})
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
		n.routes, n.reopening = want, true // or we would ask again until the app has done it
		n.mu.Unlock()
		n.reopen()
		return
	}
	n.allow(want)
	err := errors.New("this system cannot do that yet")
	want.again = n.bind.Again
	if n.setRoutes != nil {
		if err = n.serveNames(&want); err == nil || want.Internet {
			err = errors.Join(err, n.setRoutes(want))
		}
	}
	if err != nil {
		log.Print("the routes could not be set: ", err)
		// With the internet through home, going past it is worse than no internet.
		if want.Internet {
			err = fmt.Errorf("%w. There is no internet until you switch this off", err)
		} else {
			_ = n.setRoutesAny(Routes{})
			n.allow(Routes{})
		}
	}
	n.mu.Lock()
	n.routes = want
	if n.routeProblem = ""; err != nil {
		n.routeProblem = err.Error()
	}
	n.mu.Unlock()
}

// serveNames keeps the local name server running while it is needed. Only
// routesLoop calls it.
func (n *node) serveNames(r *Routes) (err error) {
	if !r.Internet {
		if n.stopNames != nil {
			n.stopNames()
			n.stopNames = nil
		}
		return nil
	}
	if n.route.dns.Load() != nil {
		return nil // there is one inside the mesh
	}
	if n.stopNames == nil {
		if n.namesPort, n.stopNames, err = localNames(n.names, n.own.DialContext); err != nil {
			return err
		}
	}
	r.names = n.namesPort
	return nil
}

const pauseFor = 5 * time.Minute

func (n *node) mayPause() bool { return n.reopen == nil && n.setRoutes != nil }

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
	always := text == netHome+" always"
	if always {
		f[1] = "on"
	}
	if len(f) != 2 || f[0] != netInternet && f[0] != netHome || f[1] != "on" && f[1] != "off" && !(f[0] == netInternet && f[1] == "pause") {
		return errors.New("please say internet or home, and on or off. For the internet also pause")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if f[1] == "pause" {
		n := d.node
		if n == nil || !d.set.Use.Internet {
			return errors.New("the internet does not go through home, so there is nothing to pause")
		}
		if !n.mayPause() {
			return errors.New("this device needs no pause, it shows login pages by itself")
		}
		n.mu.Lock()
		n.pausedUntil = time.Now().Add(pauseFor)
		n.mu.Unlock()
		log.Printf("internet through home pauses for %s", pauseFor)
		poke(n.reuse)
		return nil
	}
	if d.hub != nil {
		return errors.New("this computer is at home already")
	}
	on := f[1] == "on"
	s := d.set
	if f[0] == netInternet {
		s.Use.Internet = on
	} else {
		s.Use.Home, s.Use.Always = on, always
	}
	if n := d.node; n != nil {
		n.mu.Lock()
		offered := n.st.Share
		if on && (f[0] == netInternet && !offered.Internet || f[0] == netHome && len(offered.Home) == 0) {
			n.mu.Unlock()
			return fmt.Errorf("the hub does not offer this. Allow it there once: sudo mesh share %s on", f[0])
		}
		n.use, n.pausedUntil = s.Use, time.Time{}
		n.mu.Unlock()
		defer poke(n.reuse)
	}
	return d.changeSettings(s)
}
