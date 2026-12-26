package engine

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"log"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/jehadbaeth/sovmesh/udp"
	"golang.org/x/crypto/curve25519"
)

// A computer with a cable and Wi-Fi has several ways to the hub. The system
// picks one by its routing table and never looks at lost packets. So we send a
// small probe over every way twice a second and leave a bad one.
//
// A probe is not a WireGuard packet, because the hub would answer every valid
// one by moving our whole connection to the way it came from. It is signed, so
// the hub stays silent towards strangers.

const (
	probeType  = 0xf4 // not a WireGuard message type
	probeSize  = 27   // type, 0 question or 1 answer, sender, number, signature
	probeEvery = 500 * time.Millisecond
	probeLate  = time.Second
	keepProbes = 120
)

type probeKey [32]byte

func newProbeKey(private []byte, public string) (k probeKey, err error) {
	p, err := base64.StdEncoding.DecodeString(public)
	if err != nil {
		return k, err
	}
	s, err := curve25519.X25519(private, p)
	if err != nil {
		return k, err
	}
	// The first name of this project. Both sides must agree, so it stays.
	return sha256.Sum256(append([]byte("homemesh probe "), s...)), nil
}

func (k probeKey) sign(kind, from byte, nr [8]byte) []byte {
	p := append([]byte{probeType, kind, from}, nr[:]...)
	m := hmac.New(sha256.New, k[:])
	m.Write(p)
	return append(p, m.Sum(nil)[:16]...)
}

func (k probeKey) valid(p []byte) bool {
	return hmac.Equal(p, k.sign(p[1], p[2], [8]byte(p[3:11])))
}

// probe handles a received probe.
func (b *pathBind) probe(p []byte, from netip.AddrPort) {
	v, ok := b.probeKeys.Load(p[2])
	if !ok || !v.(probeKey).valid(p) {
		return
	}
	nr := [8]byte(p[3:11])
	switch p[1] {
	case 0:
		if b.onProbe != nil { // only the hub answers. Ours could come back to us in a mirror
			return
		}
		_ = b.SendTo(from, v.(probeKey).sign(1, p[2], nr))
	case 1:
		if f := b.onProbe; f != nil {
			f(nr)
		}
	}
}

// via is the way chosen for all packets to the hub.
type via struct {
	way
	hub []netip.AddrPort // every address of the hub
}

type way struct {
	to    netip.AddrPort
	index int // network interface
}

type wayStats struct {
	name    string
	sent    map[[8]byte]time.Time
	results []bool // newest last
	rtt     time.Duration
	next    time.Time
	shut    time.Time // the hub was lost on this way, see hubLoop
}

const shutFor = 5 * time.Minute

func (s *wayStats) add(ok bool) {
	s.results = append(s.results, ok)
	if len(s.results) > keepProbes {
		s.results = s.results[1:]
	}
}

// last tells whether the newest n probes all had this result.
func (s *wayStats) last(n int, ok bool) bool {
	return len(s.results) >= n && !slices.Contains(s.results[len(s.results)-n:], !ok)
}

func (s *wayStats) lost() (n int) {
	for _, ok := range s.results {
		if !ok {
			n++
		}
	}
	return
}

// cost is the delay, and 10 ms more for each percent of lost packets. One or two
// lost packets say nothing.
func (s *wayStats) cost() time.Duration {
	c := s.rtt
	if n := s.lost(); n > 2 {
		c += time.Duration(n) * time.Second / time.Duration(len(s.results))
	}
	return c
}

// better returns a way that is clearly better than the one in use. The margin
// keeps us from jumping between two equal ways.
func better(ways map[way]*wayStats, now way) (best way, found bool) {
	c := ways[now]
	if c == nil {
		return
	}
	dead := c.last(3, false)
	for w, s := range ways {
		if w == now || !s.last(3, true) {
			continue
		}
		if !dead && time.Now().Before(s.shut) {
			continue
		}
		if !dead && (len(c.results) < 20 || len(s.results) < 20 || s.cost()+25*time.Millisecond > c.cost()) {
			continue
		}
		if !found || s.cost() < ways[best].cost() {
			best, found = w, true
		}
	}
	return
}

// realInterfaces lists interfaces that can lead to the hub.
func realInterfaces() (out []net.Interface) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if usable(i) {
			out = append(out, i)
		}
	}
	return
}

// waysTo combines every interface with every address of the same family.
func waysTo(hub []netip.AddrPort) map[way]string {
	out := map[way]string{}
	for _, i := range realInterfaces() {
		var v4, v6 bool
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				v4 = v4 || p.Addr().Is4()
				v6 = v6 || p.Addr().Is6() && p.Addr().IsGlobalUnicast()
			}
		}
		for _, h := range hub {
			if h.Addr().Is4() && v4 || h.Addr().Is6() && v6 {
				out[way{h, i.Index}] = i.Name
			}
		}
	}
	return out
}

// systemWay is the way that the routing table gives to the address in use.
func (n *node) systemWay() (w way, ok bool) {
	k, _ := keyHex(n.st.HubKey) // never changes
	to, err := netip.ParseAddrPort(n.endpoints()[k])
	if err != nil {
		return
	}
	c, err := dialMarked(to)
	if err != nil {
		return
	}
	defer c.Close()
	src := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
	for _, i := range realInterfaces() {
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Unmap() == src {
				return way{to, i.Index}, true
			}
		}
	}
	return
}

func (n *node) waysLoop() {
	if !udp.CanChooseInterface {
		return
	}
	for n.pause(probeEvery) {
		n.mu.Lock()
		hub := slices.Clone(n.st.HubAddrs)
		n.mu.Unlock()
		found := waysTo(hub)
		n.wayMu.Lock()
		now := time.Now()
		for w := range n.ways {
			if _, ok := found[w]; !ok {
				delete(n.ways, w)
			}
		}
		type out struct {
			way
			nr [8]byte
		}
		var send []out
		for w, name := range found {
			s := n.ways[w]
			if s == nil {
				s = &wayStats{name: name, sent: map[[8]byte]time.Time{}}
				n.ways[w] = s
			}
			for nr, t := range s.sent {
				if now.Sub(t) > probeLate {
					delete(s.sent, nr)
					s.add(false)
				}
			}
			if len(found) < 2 || now.Before(s.next) {
				continue
			}
			if s.last(20, false) { // leads nowhere, look again from time to time
				s.next = now.Add(10 * time.Second)
			}
			var nr [8]byte
			_, _ = rand.Read(nr[:])
			s.sent[nr] = now
			send = append(send, out{w, nr})
		}
		n.wayMu.Unlock()
		for _, o := range send {
			if n.bind.SendVia(o.to, n.probeKey.sign(0, n.id, o.nr), o.index) != nil {
				continue // counts as lost
			}
		}
		n.chooseWay(hub, found)
	}
}

func (n *node) chooseWay(hub []netip.AddrPort, found map[way]string) {
	v := n.bind.via.Load()
	if v != nil {
		if _, ok := found[v.way]; !ok || !slices.Equal(v.hub, hub) {
			n.bind.via.CompareAndSwap(v, nil) // the system decides again
			return
		}
	}
	if len(found) < 2 || n.bind.choosing(HubID) {
		return
	}
	var now way
	if v != nil {
		now = v.way
	} else if w, ok := n.systemWay(); ok {
		now = w
	} else {
		return
	}
	n.wayMu.Lock()
	defer n.wayMu.Unlock()
	w, ok := better(n.ways, now)
	if !ok {
		return
	}
	a, b := n.ways[now], n.ways[w]
	log.Printf("%s loses %d of %d packets, %s. Using %s, %d of %d, %s", a.name, a.lost(), len(a.results), a.rtt.Round(time.Millisecond),
		b.name, b.lost(), len(b.results), b.rtt.Round(time.Millisecond))
	n.bind.via.Store(&via{w, hub})
}

func (n *node) onProbe(nr [8]byte) {
	n.wayMu.Lock()
	defer n.wayMu.Unlock()
	if _, ok := n.detour.asked[nr]; ok {
		n.detour.asked[nr] = true
		return
	}
	for _, s := range n.ways {
		if t, ok := s.sent[nr]; ok {
			delete(s.sent, nr)
			d := time.Since(t)
			if s.rtt == 0 {
				s.rtt = d
			}
			s.rtt += (d - s.rtt) / 8
			s.add(true)
			return
		}
	}
}
