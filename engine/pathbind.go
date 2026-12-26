package engine

import (
	"crypto/sha256"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jehadbaeth/sovmesh/udp"
	"golang.zx2c4.com/wireguard/conn"
)

const (
	primeTTL   = 4 // opens our NAT, expires before the peer's NAT
	primeFor   = 3 * time.Second
	raceFor    = 9 * time.Second
	openerType = 0xf5                  // not a WireGuard message type
	searchGap  = 30 * time.Millisecond // repeated bursts of new flows broke IPv4 on a phone hotspot
)

// unknownEndpoint stands for "peer ID has no working address yet". WireGuard is
// given this address, and pathBind replaces it with all current candidates. When
// the peer answers, WireGuard follows the real source address by itself.
func unknownEndpoint(id byte) netip.AddrPort {
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 0, 2, id}), 1)
}

type attempt struct {
	now    []netip.AddrPort // LAN, IPv6, known addresses
	primed []netip.AddrPort // public IPv4, only after priming
	search []netip.AddrPort // port block, spread out, once
	open   bool             // priming is over
	// Two WireGuard handshakes started at the same moment cancel each other. So
	// one side starts it, and the passive side only opens its NAT and firewall.
	passive bool
	// token marks this race's openers. A valid opener from an address nobody
	// announced shows a path that only its sender could know, for example out of
	// a second NAT. We answer there too.
	token   [8]byte
	learned []netip.AddrPort
	last    []byte // newest handshake, sent again when priming is over
	// Until then everything goes to all addresses, see moved.
	fan time.Time
}

type pathBind struct {
	*udp.Bind
	mu     sync.Mutex
	try    map[byte]*attempt
	seen   [64][sha256.Size]byte // newest handshakes received
	seenAt int
	// blocked makes a test cut the direct paths to one port.
	blocked atomic.Pointer[func(netip.AddrPort) bool]
	packets atomic.Int64 // sent and received, for tests

	probeKeys sync.Map // device ID: probeKey
	onProbe   func(nr [8]byte)
	short     atomic.Pointer[shortcut]
	via       atomic.Pointer[via] // nil: the system's routing table decides
}

func newPathBind(p udp.Prepare) *pathBind {
	return &pathBind{Bind: udp.New(p), try: map[byte]*attempt{}}
}

// Open filters repeated handshakes. The same handshake arrives over several
// paths, and wireguard-go checks for replays before it takes the lock to store
// the handshake. Two copies at the same moment both pass, and the two sides end
// up with different keys.
func (b *pathBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	fns, actual, err := b.Bind.Open(port)
	for i, f := range fns {
		fns[i] = func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
			for {
				n, err := f(bufs, sizes, eps)
				if err != nil || n != 1 {
					return n, err
				}
				b.packets.Add(1)
				p := bufs[0][:sizes[0]]
				if len(p) == 9 && p[0] == openerType {
					if e, ok := eps[0].(*conn.StdNetEndpoint); ok {
						b.learn([8]byte(p[1:]), e.AddrPort)
					}
					continue
				}
				if len(p) == probeSize && p[0] == probeType {
					if e, ok := eps[0].(*conn.StdNetEndpoint); ok {
						b.probe(p, e.AddrPort)
					}
					continue
				}
				if !b.repeated(p) {
					return n, err
				}
			}
		}
	}
	return fns, actual, err
}

func (b *pathBind) learn(token [8]byte, from netip.AddrPort) {
	from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
	if f := b.blocked.Load(); f != nil && (*f)(from) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range b.try {
		if a.token == token && token != [8]byte{} && len(a.learned) < 4 &&
			!slices.Contains(a.now, from) && !slices.Contains(a.learned, from) {
			a.learned = append(a.learned, from)
		}
	}
}

func (b *pathBind) repeated(p []byte) bool {
	if len(p) != 148 || p[0] != handshake {
		return false
	}
	sum := sha256.Sum256(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if slices.Contains(b.seen[:], sum) {
		return true
	}
	b.seen[b.seenAt%len(b.seen)] = sum
	b.seenAt++
	return false
}

func (b *pathBind) sendAll(to []netip.AddrPort, pkt []byte) {
	for _, t := range to {
		if f := b.blocked.Load(); f != nil && (*f)(t) {
			continue
		}
		_ = b.SendTo(t, pkt) // a family without a route must not stop the others
	}
}

func (b *pathBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	b.packets.Add(int64(len(bufs)))
	e, ok := ep.(*conn.StdNetEndpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	a4 := e.Addr().Unmap()
	if !a4.Is4() || a4.As4()[0] != 192 || a4.As4()[1] != 0 || a4.As4()[2] != 2 {
		if f := b.blocked.Load(); f != nil && (*f)(e.AddrPort) {
			return nil
		}
		if all := b.fanOut(netip.AddrPortFrom(a4, e.Port())); all != nil {
			for _, buf := range bufs {
				b.sendAll(all, buf)
			}
			return nil
		}
		if s := b.short.Load(); s != nil && s.from == netip.AddrPortFrom(a4, e.Port()) && time.Now().Before(s.until) {
			for _, buf := range bufs {
				if err := b.SendTo(s.to, buf); err != nil {
					return err
				}
			}
			return nil
		}
		if v := b.via.Load(); v != nil && slices.Contains(v.hub, netip.AddrPortFrom(a4, e.Port())) {
			for _, buf := range bufs {
				if b.SendVia(v.to, buf, v.index) != nil { // the interface may be gone
					_ = b.SendTo(e.AddrPort, buf)
				}
			}
			return nil
		}
		return b.Bind.Send(bufs, ep)
	}
	id := a4.As4()[3]
	for _, buf := range bufs {
		if len(buf) > 0 && buf[0] != handshake {
			b.mu.Lock()
			var all []netip.AddrPort
			if a := b.try[id]; a != nil && time.Now().Before(a.fan) {
				all = slices.Clone(a.now)
			}
			b.mu.Unlock()
			b.sendAll(all, buf)
			continue
		}
		if len(buf) == 0 || buf[0] != handshake {
			continue
		}
		pkt := slices.Clone(buf)
		b.mu.Lock()
		a := b.try[id]
		if a == nil || a.passive {
			b.mu.Unlock()
			continue
		}
		a.last = pkt
		now, search := append(slices.Clone(a.now), a.learned...), a.search
		if a.open {
			now = append(now, a.primed...)
		}
		a.search = nil
		b.mu.Unlock()
		b.sendAll(now, pkt)
		if len(search) > 0 {
			go func() {
				for _, t := range search {
					time.Sleep(searchGap)
					if !b.trying(id, a) {
						return
					}
					b.sendAll([]netip.AddrPort{t}, pkt)
				}
			}()
		}
	}
	return nil
}

// fanOut returns all addresses of the hub while the path to it is being chosen
// again, if to is one of them.
func (b *pathBind) fanOut(to netip.AddrPort) []netip.AddrPort {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.try[HubID]
	if a == nil || time.Now().After(a.fan) || !slices.Contains(a.now, to) {
		return nil
	}
	return slices.Clone(a.now)
}

// choosing tells whether fanOut is at work.
func (b *pathBind) choosing(id byte) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.try[id]
	return a != nil && time.Now().Before(a.fan)
}

func (b *pathBind) trying(id byte, a *attempt) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.try[id] == a
}

// update adds addresses that arrive while a race is still priming. Later ones
// wait for the next race: a full packet to a NAT that is not primed towards us
// can cost the peer its port.
func (b *pathBind) update(id byte, i peerInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.try[id]
	if a == nil || a.open {
		return
	}
	for _, x := range i.Addrs {
		if !slices.Contains(a.now, x) {
			a.now = append(slices.Clone(a.now), x)
		}
	}
	if i.Public.IsValid() && !slices.Contains(a.primed, i.Public) {
		a.primed = append(slices.Clone(a.primed), i.Public)
	}
}

func (b *pathBind) set(id byte, a *attempt) {
	b.mu.Lock()
	if a == nil {
		delete(b.try, id)
	} else {
		b.try[id] = a
	}
	b.mu.Unlock()
}

// run opens our NAT and firewall towards all candidates and repeats the newest
// handshake until a path has won. Both sides must run it at the same time.
func (b *pathBind) run(id byte, a *attempt, won func() bool) {
	opener := append([]byte{openerType}, a.token[:]...)
	start := time.Now()
	for time.Since(start) < raceFor && !won() && b.trying(id, a) {
		b.mu.Lock()
		a.open = time.Since(start) >= primeFor
		pkt := opener
		if !a.passive && a.last != nil {
			pkt = a.last
		}
		open, now, primed := a.open, append(slices.Clone(a.now), a.learned...), a.primed
		b.mu.Unlock()
		b.sendAll(now, pkt)
		if open {
			b.sendAll(primed, pkt)
		} else {
			for _, p := range primed {
				if f := b.blocked.Load(); f == nil || !(*f)(p) {
					_ = b.SendToTTL(p, opener, primeTTL)
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
}
