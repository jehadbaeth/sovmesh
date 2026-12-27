package engine

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// Internet through home on macOS. The routes lead into the mesh, and the packet
// filter pf stops everything that would go past it, see block_linux.go for the
// same thing there:
//
//   - our own packets are known by a group that only our program has. They leave
//     by the real network card, because their sockets name it
//   - questions for names are turned around to our own small server, whoever they
//     were meant for, see localNames
//   - nothing else leaves, except for the network here and what a computer needs
//     to get an address
//
// The filter stays after a crash. After a restart of the computer it is gone until
// our service starts, macOS offers no earlier moment.
const (
	ourGroup = 28004
	// The main rules of macOS look into everything below com.apple.
	anchor = "com.apple/sovmesh"
	pfctl  = "/sbin/pfctl"
)

var (
	aroundMesh atomic.Bool // set before the routes
	outerNow   atomic.Int64
	halves     = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1")}
)

// outerCard is the card with the default route of the system. We add only halves,
// so that one stays as it is. 0 lets the system decide.
//
// It asks the routing table, so that it is also right for a second program of
// ours, such as the hub in our test.
func outerCard() int {
	through, best := aroundMesh.Load(), 0
	var gate route.Addr
	own := map[int]route.Addr{} // default routes that only sockets of that card use
	rib, err := route.FetchRIB(unix.AF_INET, route.RIBTypeRoute, 0)
	if err != nil {
		return 0
	}
	ms, err := route.ParseRIB(route.RIBTypeRoute, rib)
	if err != nil {
		return 0
	}
	for _, m := range ms {
		r, ok := m.(*route.RouteMessage)
		if !ok || r.Flags&unix.RTF_UP == 0 || len(r.Addrs) <= unix.RTAX_NETMASK {
			continue
		}
		to, ok := r.Addrs[unix.RTAX_DST].(*route.Inet4Addr)
		if !ok || to.IP != [4]byte{} {
			continue
		}
		if mask, ok := r.Addrs[unix.RTAX_NETMASK].(*route.Inet4Addr); ok && mask.IP != [4]byte{} {
			through = true // one of our halves
			continue
		}
		if r.Flags&onlyForCard != 0 {
			own[r.Index] = r.Addrs[unix.RTAX_GATEWAY]
		} else if best == 0 {
			best, gate = r.Index, r.Addrs[unix.RTAX_GATEWAY]
		}
	}
	if !through {
		return 0
	}
	if best == 0 {
		return 1 // the loopback interface: nowhere is better than in circles
	}
	// The halves hide the default route from sockets that name the card. macOS
	// gives a route of its own only to the cards that are not the main one.
	if has, ok := own[best]; !ok || !sameGate(has, gate) {
		if ok {
			_ = cardRoute(unix.RTM_DELETE, best, has)
		}
		if err := cardRoute(unix.RTM_ADD, best, gate); err != nil {
			detail("routes", "%v", err)
		} else {
			cardRouteAt.Store(&cardGate{best, gate})
		}
	}
	return best
}

const onlyForCard = 0x1000000 // RTF_IFSCOPE

type cardGate struct {
	card int
	gate route.Addr
}

var cardRouteAt atomic.Pointer[cardGate] // the one that we have added last

func sameGate(a, b route.Addr) bool {
	x, ok1 := a.(*route.Inet4Addr)
	y, ok2 := b.(*route.Inet4Addr)
	return ok1 == ok2 && (!ok1 || x.IP == y.IP)
}

// cardRoute adds or deletes the default route for sockets that name this card.
func cardRoute(what, card int, gate route.Addr) error {
	m := route.RouteMessage{Version: unix.RTM_VERSION, Type: what, Flags: unix.RTF_UP | unix.RTF_STATIC | onlyForCard, ID: uintptr(os.Getpid()), Seq: 1, Index: card,
		Addrs: make([]route.Addr, unix.RTAX_NETMASK+1)}
	if _, ok := gate.(*route.Inet4Addr); ok {
		m.Flags |= unix.RTF_GATEWAY
	}
	m.Addrs[unix.RTAX_DST], m.Addrs[unix.RTAX_GATEWAY], m.Addrs[unix.RTAX_NETMASK] = &route.Inet4Addr{}, gate, &route.Inet4Addr{}
	if err := sendRoute(&m); err != nil {
		return fmt.Errorf("default route of card %d: %w", card, err)
	}
	return nil
}

// markSocket is called for new sockets, and again while they are open, because
// the best card changes.
func markSocket(fd uintptr) error {
	card := outerCard()
	if old := outerNow.Swap(int64(card)); old != int64(card) {
		log.Printf("our own packets leave by network card %d, before %d (0: macOS decides)", card, old)
	}
	// An error means that it is a socket for IPv6, for which we set no route.
	_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, card)
	return nil
}

// block writes the rules in one step. port is where our name server listens, 0
// refuses all questions.
func block(port uint16) error {
	var b strings.Builder
	add := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	if port != 0 {
		add("rdr pass on lo0 inet proto { tcp udp } from any to any port 53 -> 127.0.0.1 port %d", port)
		add("rdr pass on lo0 inet6 proto { tcp udp } from any to any port 53 -> ::1 port %d", port)
	}
	add("pass quick on lo0 all flags any")
	add("pass out quick proto { tcp udp } all group %d flags any", ourGroup)
	if i := utun.Load(); i != nil {
		add("pass quick on %s all flags any", i.Name)
	}
	add("pass out quick inet proto udp from any port 68 to any port 67")
	add("pass out quick inet6 proto udp from any port 546 to any port 547")
	add("pass out quick inet6 proto icmp6 all icmp6-type { 133 135 136 }")
	if port != 0 {
		add("pass out quick route-to (lo0 127.0.0.1) inet proto { tcp udp } from any to any port 53")
		add("pass out quick route-to (lo0 ::1) inet6 proto { tcp udp } from any to any port 53")
	}
	add("block return out quick proto { tcp udp } from any to any port { 53 853 }")
	add("block return out quick inet from any to %s", netip.PrefixFrom(MeshIP(0), 24)) // never over another card
	add("pass out quick inet from any to { 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 224.0.0.0/4 255.255.255.255 } flags any")
	add("pass out quick inet6 from any to { fe80::/10 fc00::/7 ff00::/8 } flags any")
	add("block return out quick all")
	main, err := run(pfctl, "-sr")
	if err == nil && !strings.Contains(main, `"com.apple/*"`) {
		if strings.Contains(main, "pass") || strings.Contains(main, "block") || strings.Contains(main, "anchor") {
			return errors.New("another program has replaced the rules of the packet filter of macOS")
		}
		_, err = run(pfctl, "-f", "/etc/pf.conf")
	}
	if err != nil {
		return err
	}
	if _, err := runWith(b.String(), pfctl, "-a", anchor, "-f", "-"); err != nil {
		return fmt.Errorf("the packet filter refuses the block: %w", err)
	}
	if on, _ := run(pfctl, "-s", "info"); !strings.Contains(on, "Status: Enabled") {
		if _, err := run(pfctl, "-E"); err != nil {
			return err
		}
	}
	return nil
}

// unblock leaves the filter itself switched on. Without rules it does nothing.
func unblock() error {
	_, err := run(pfctl, "-a", anchor, "-F", "all")
	return err
}

// stillBlocked: other programs switch the filter off or load new rules.
func stillBlocked() bool {
	rules, err := run(pfctl, "-a", anchor, "-sr")
	if err != nil || !strings.Contains(rules, "block") {
		return false
	}
	on, err := run(pfctl, "-s", "info")
	return err == nil && strings.Contains(on, "Status: Enabled")
}

// ReleaseMesh removes everything that would stay after the end of the program.
// The routes disappear with the interface.
func ReleaseMesh() {
	if err := unblock(); err != nil {
		detail("routes", "removing the block: %v", err)
	}
}

// BlockEarly closes everything while the service starts.
func BlockEarly(dir string) error { return blockEarly(dir, func() error { return block(0) }) }

// routesFor returns the function that sets the routes of this system.
func routesFor(string) func(Routes) error {
	var mu sync.Mutex
	var now []netip.Prefix
	return func(r Routes) error {
		mu.Lock()
		defer mu.Unlock()
		i := utun.Load()
		if i == nil {
			return errors.New("there is no interface")
		}
		if r.Internet { // first the block, so that nothing leaves while the rest changes
			if err := block(r.names); err != nil {
				return err
			}
			aroundMesh.Store(true)
			if r.again != nil {
				r.again()
			}
		}
		for _, p := range now {
			if err := changeRoute(unix.RTM_DELETE, i, p); err != nil {
				detail("routes", "%v", err) // the interface may be gone already
			}
		}
		now = nil
		want := r.Home
		if r.Internet {
			want = append(append([]netip.Prefix{}, halves...), r.Home...)
		}
		for _, p := range want {
			if err := changeRoute(unix.RTM_ADD, i, p); err != nil {
				return err
			}
			now = append(now, p)
		}
		if r.Internet {
			return nil
		}
		aroundMesh.Store(false)
		if g := cardRouteAt.Swap(nil); g != nil {
			_ = cardRoute(unix.RTM_DELETE, g.card, g.gate) // gone already if the card is
		}
		if r.again != nil {
			r.again()
		}
		return unblock()
	}
}

// bindIface keeps the outer sockets on one network interface.
func bindIface(name string) func(uintptr) error {
	return func(fd uintptr) error {
		i, err := net.InterfaceByName(name)
		if err != nil {
			return err
		}
		n := i.Index
		v4 := unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, n)
		v6 := unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, n)
		if v4 != nil && v6 != nil {
			return v4
		}
		return nil
	}
}

// systemServers asks macOS for its name servers. The file resolv.conf there
// carries the ones of the main network.
func systemServers() []netip.AddrPort { return resolvConf() }

func init() {
	ownDial = func(_, _ string, raw syscall.RawConn) error {
		return raw.Control(func(fd uintptr) { _ = markSocket(fd) })
	}
}

// OwnGroup marks all packets of this program for the block.
func OwnGroup() error { return syscall.Setegid(ourGroup) }

// PreparePlace makes the folders of the service.
func PreparePlace() error {
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{{place, 0o755}, {DefaultDir(), 0o700}, {"/var/run/sovmesh", 0o755}} {
		if err := os.MkdirAll(d.path, d.mode); err != nil {
			return err
		}
		if err := errors.Join(os.Chown(d.path, 0, 0), os.Chmod(d.path, d.mode)); err != nil { // despite our umask
			return err
		}
	}
	return nil
}
