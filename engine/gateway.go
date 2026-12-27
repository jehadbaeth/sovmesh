package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	ipv4stack "gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

// The gateway lets devices use the internet and the home network of the hub.
//
// It works without the system: a built-in stack ends each connection of a device
// here, and an ordinary connection of this program goes on from here. So nothing
// has to be changed in the firewall or the routing of the hub, it needs no
// further rights, and it is gone when the program ends. Both parts are off until
// the owner switches them on.

const canShare = "share"

// Share is what the hub offers.
type Share struct {
	Internet bool           `json:"internet,omitempty"`
	Home     []netip.Prefix `json:"home,omitempty"`
}

func (s Share) equal(o Share) bool { return s.Internet == o.Internet && slices.Equal(s.Home, o.Home) }

// homeDNS is where a device sends its DNS questions while its internet traffic
// goes through home. The hub answers them.
var homeDNS = netip.AddrFrom4([4]byte{10, netCtl, 1, 2})

const (
	maxFlow  = 2000 // connections at a time
	maxEach  = 1000 // and of one device
	udpQuiet = 2 * time.Minute
)

type gateway struct {
	link    *channel.Endpoint
	close   func()
	out     func(p []byte)
	share   atomic.Pointer[Share]
	outside atomic.Pointer[netip.Addr] // our own public address
	limits  func(id byte) (*limit, bool)
	dns     *nameServer
	open    atomic.Int64
	pings   chan struct{}
	told    teller
	own     atomic.Pointer[[]netip.Addr] // addresses of this computer
	each    [256]atomic.Int64            // open connections of each device
	live    sync.Map                     // *passage: true
	dial    func(network, addr string) (net.Conn, error)
}

// ownDial prepares the sockets of the gateway, nil where nothing is needed.
var ownDial func(network, address string, raw syscall.RawConn) error

func newGateway(out func([]byte), limits func(byte) (*limit, bool), names func() map[string]byte) (*gateway, error) {
	// Not builtInStack: it drops packets when it takes them for every address,
	// because the sender then looks like itself.
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4stack.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(2048, MTU, "")
	sack, rack := tcpip.TCPSACKEnabled(true), tcpip.TCPRecovery(0) // see noRACK
	for _, e := range []tcpip.Error{
		s.CreateNIC(1, link),
		s.SetPromiscuousMode(1, true), // take packets for every address
		s.SetSpoofing(1, true),        // and answer from it
		s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack),
		s.SetTransportProtocolOption(tcp.ProtocolNumber, &rack),
	} {
		if e != nil {
			s.Close()
			return nil, errors.New(e.String())
		}
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	ctx, stop := context.WithCancel(context.Background())
	g := &gateway{link: link, close: func() { stop(); s.Close() }, out: out, limits: limits, pings: make(chan struct{}, 50), dial: (&net.Dialer{Timeout: 15 * time.Second, Control: ownDial}).Dial,
		dns: &nameServer{names: names, servers: systemServers, free: make(chan struct{}, 200)}}
	g.share.Store(&Share{})
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s, 0, 512, g.tcp).HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, g.udp).HandlePacket)
	go g.pump(ctx)
	return g, nil
}

func (g *gateway) pump(ctx context.Context) {
	for {
		pkt := g.link.ReadContext(ctx)
		if pkt == nil {
			return
		}
		v := pkt.ToView()
		pkt.DecRef()
		p := append([]byte(nil), v.AsSlice()...)
		v.Release()
		if len(p) >= 20 && p[0]>>4 == 4 && inNet(p[16:], netMesh) {
			g.out(p)
		}
	}
}

func publicAddr(a netip.Addr) bool {
	b := a.As4()
	return a.IsGlobalUnicast() && !a.IsPrivate() && b[0] != 0 && b[0] < 224 && !(b[0] == 100 && b[1]&0xc0 == 64) && !(b[0] == 192 && b[1] == 0 && b[2] == 0) && !(b[0] == 198 && b[1]&0xfe == 18)
}

// passage is one open connection through here.
type passage struct {
	from  byte
	to    netip.AddrPort
	close func()
}

// namesFor leaves out devices that the asking one must not know about.
func (g *gateway) namesFor(from byte) func() map[string]byte {
	return func() map[string]byte {
		all := g.dns.names()
		if l, _ := g.limits(from); l != nil {
			maps.DeleteFunc(all, func(_ string, id byte) bool { return id != from && id != HubID && !l.reaches(id) })
		}
		return all
	}
}

// recheck ends connections that would be refused now.
func (g *gateway) recheck() {
	g.live.Range(func(k, _ any) bool {
		if c := k.(*passage); !g.allows(c.from, c.to) {
			detail("gateway", "device %d has lost the right to a connection, ending it", c.from)
			c.close()
		}
		return true
	})
}

func (g *gateway) keep(from byte, to netip.AddrPort, end func()) (forget func()) {
	c := &passage{from, to, end}
	g.live.Store(c, true)
	return func() { g.live.Delete(c) }
}

func (g *gateway) allows(from byte, to netip.AddrPort) bool {
	return to.Port() == 53 && g.mayAsk(from) || g.may(from, to)
}

// enter counts a connection, unless there are too many.
func (g *gateway) enter(from byte) bool {
	if g.open.Load() >= maxFlow || g.each[from].Load() >= maxEach {
		return false
	}
	g.open.Add(1)
	g.each[from].Add(1)
	return true
}

func (g *gateway) leave(from byte) { g.open.Add(-1); g.each[from].Add(-1) }

// may decides about one target. Everything that is neither in the home network
// nor public is refused, such as containers and other VPNs. This computer has an
// address in the home network too. There a limited device may use only what it
// may use on the hub. Port 0 is a ping.
func (g *gateway) may(from byte, at netip.AddrPort) bool {
	to := at.Addr()
	l, known := g.limits(from)
	if !known {
		return false
	}
	s := g.share.Load()
	if slices.ContainsFunc(s.Home, func(p netip.Prefix) bool { return p.Contains(to) }) {
		if own := g.own.Load(); l != nil && (own == nil || slices.Contains(*own, to)) {
			ports := l.ports(HubID)
			if at.Port() == 0 && len(ports) == 0 || at.Port() != 0 && !slices.ContainsFunc(ports, func(r portRange) bool { return r[0] <= at.Port() && at.Port() <= r[1] }) {
				return false
			}
		}
		return l.reachesNet(netHome)
	}
	if e := g.outside.Load(); e != nil && *e == to { // our own router from behind
		return false
	}
	return s.Internet && publicAddr(to) && l.reachesNet(netInternet)
}

func (g *gateway) mayAsk(from byte) bool {
	l, known := g.limits(from)
	return known && g.share.Load().Internet && l.reachesNet(netInternet)
}

func (g *gateway) refused(from byte, to netip.AddrPort) {
	if n, now := g.told.tell(from); now {
		detail("gateway", "refused %d connections of device %d, the last one to %s", n, from, to)
	}
}

// take gets a packet of a device that is not for the mesh.
func (g *gateway) take(p []byte) {
	if s := g.share.Load(); !s.Internet && len(s.Home) == 0 {
		return
	}
	if p[9] == 1 {
		g.ping(p)
		return
	}
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(p)})
	g.link.InjectInbound(header.IPv4ProtocolNumber, pkt)
	pkt.DecRef()
}

func ends(id stack.TransportEndpointID) (from byte, to netip.AddrPort) {
	f := id.RemoteAddress.As4()
	return f[3], netip.AddrPortFrom(netip.AddrFrom4(id.LocalAddress.As4()), id.LocalPort)
}

func (g *gateway) tcp(r *tcp.ForwarderRequest) {
	from, to := ends(r.ID())
	dns := to.Port() == 53 && g.mayAsk(from)
	if !dns && !g.may(from, to) || !g.enter(from) {
		g.refused(from, to)
		r.Complete(true)
		return
	}
	defer g.leave(from)
	var out net.Conn
	if !dns {
		var err error
		if out, err = g.dial("tcp4", to.String()); err != nil {
			detail("gateway", "device %d to %s: %v", from, to, err)
			r.Complete(true)
			return
		}
		defer out.Close()
	}
	var wq waiter.Queue
	ep, e := r.CreateEndpoint(&wq)
	if e != nil {
		r.Complete(true)
		return
	}
	r.Complete(false)
	ep.SocketOptions().SetKeepAlive(true)
	in := gonet.NewTCPConn(&wq, ep)
	defer in.Close()
	defer g.keep(from, to, func() {
		in.Close()
		if out != nil {
			out.Close()
		}
	})()
	if dns {
		g.dns.serveConn(in, g.namesFor(from))
		return
	}
	start := time.Now()
	var up, down int64
	done := make(chan struct{})
	go func() {
		up, _ = io.Copy(out, in)
		_ = out.(*net.TCPConn).CloseWrite()
		close(done)
	}()
	down, _ = io.Copy(in, out)
	_ = in.CloseWrite()
	select {
	case <-done:
	case <-time.After(time.Minute): // the other half is dead
		in.Close()
		out.Close()
		<-done
	}
	// Without the address: the log must not become a list of visited websites.
	detail("gateway", "device %d to port %d: %d bytes up, %d down, %s", from, to.Port(), up, down, time.Since(start).Round(time.Millisecond))
}

func (g *gateway) udp(r *udp.ForwarderRequest) {
	from, to := ends(r.ID())
	dns := to.Port() == 53 && g.mayAsk(from)
	if !dns && !g.may(from, to) || !g.enter(from) {
		g.refused(from, to)
		return
	}
	var wq waiter.Queue
	ep, e := r.CreateEndpoint(&wq)
	if e != nil {
		g.leave(from)
		return
	}
	in := gonet.NewUDPConn(&wq, ep)
	go func() {
		defer g.leave(from)
		defer in.Close()
		defer g.keep(from, to, func() { in.Close() })()
		if dns {
			g.dns.serveQuestions(in, g.namesFor(from))
			return
		}
		out, err := g.dial("udp4", to.String())
		if err != nil {
			detail("gateway", "device %d to %s: %v", from, to, err)
			return
		}
		defer out.Close()
		var last atomic.Int64
		last.Store(time.Now().UnixNano())
		relay := func(dst, src net.Conn) {
			defer in.Close()
			defer out.Close()
			buf := make([]byte, 65535)
			for {
				_ = src.SetReadDeadline(time.Now().Add(udpQuiet))
				n, err := src.Read(buf)
				if n > 0 {
					last.Store(time.Now().UnixNano())
					_, _ = dst.Write(buf[:n])
				}
				var t net.Error
				if errors.As(err, &t) && t.Timeout() && time.Since(time.Unix(0, last.Load())) < udpQuiet {
					continue // the other direction is busy
				}
				if err != nil && !errors.Is(err, syscall.ECONNREFUSED) {
					return
				}
			}
		}
		go relay(out, in)
		relay(in, out)
	}()
}

// ping passes an echo request on. A stack that takes every address would answer
// all of them itself, which would be a lie.
func (g *gateway) ping(p []byte) {
	h := int(p[0]&15) * 4
	from, to := p[15], netip.AddrFrom4([4]byte(p[16:20]))
	if len(p) < h+8 || h < 20 || p[h] != 8 || !g.may(from, netip.AddrPortFrom(to, 0)) {
		return
	}
	select {
	case g.pings <- struct{}{}:
	default:
		return
	}
	p = append([]byte(nil), p...)
	go func() {
		defer func() { <-g.pings }()
		c, err := icmp.ListenPacket("udp4", "0.0.0.0")
		if err != nil {
			detail("gateway", "ping is not possible: %v", err)
			return
		}
		defer c.Close()
		body := p[h+8:]
		m := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{Seq: 1, Data: body}}
		b, err := m.Marshal(nil)
		if err != nil {
			return
		}
		if _, err := c.WriteTo(b, &net.UDPAddr{IP: to.AsSlice()}); err != nil {
			return
		}
		_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
		buf := make([]byte, 65535)
		n, _, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		if a, err := icmp.ParseMessage(1, buf[:n]); err != nil || a.Type != ipv4.ICMPTypeEchoReply {
			return
		}
		src, dst := [4]byte(p[12:16]), [4]byte(p[16:20])
		copy(p[12:], dst[:])
		copy(p[16:], src[:])
		p[8], p[h] = 64, 0
		setSum(p[:h], 10)
		setSum(p[h:], 2)
		g.out(p)
	}()
}

// setSum writes the internet checksum of b at position at.
func setSum(b []byte, at int) {
	b[at], b[at+1] = 0, 0
	binary.BigEndian.PutUint16(b[at:], ^sum16(b, 0))
}

func sum16(b []byte, s uint32) uint16 {
	for ; len(b) > 1; b = b[2:] {
		s += uint32(binary.BigEndian.Uint16(b))
	}
	if len(b) == 1 {
		s += uint32(b[0]) << 8
	}
	for s>>16 != 0 {
		s = s&0xffff + s>>16
	}
	return uint16(s)
}

// homeNets are the private networks that this computer is in, without
// containers and VPNs.
func homeNets() (out []netip.Prefix) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if !usable(i) {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && p.Addr().Is4() && p.Addr().IsPrivate() && p.Bits() >= 16 && p.Bits() < 32 && !p.Contains(MeshIP(HubID)) {
				out = append(out, p.Masked())
			}
		}
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(out)
}

// ownAddrs are all IPv4 addresses of this computer.
func ownAddrs() (out []netip.Addr) {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Unmap().Is4() {
			out = append(out, p.Addr().Unmap())
		}
	}
	return
}

// resolvConf reads the name servers of a Unix system.
func resolvConf() (out []netip.AddrPort) {
	b, _ := os.ReadFile("/etc/resolv.conf")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil {
				out = append(out, netip.AddrPortFrom(a, 53))
			}
		}
	}
	return
}

// --- the hub

// gatewayLoop keeps what the hub offers up to date.
func (h *hub) gatewayLoop(wanted func() (internet, home bool)) {
	g, err := newGateway(func(p []byte) {
		h.st.route.sent[p[19]].Add(uint64(len(p)))
		select {
		case h.st.route.out <- p:
		case <-h.st.done:
		}
	}, func(id byte) (*limit, bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		m := h.members[id]
		if m == nil {
			return nil, false
		}
		return m.limit, true
	}, h.names)
	if err != nil {
		log.Print("the internet and the home network cannot be shared: ", err)
		return
	}
	h.st.route.gateway.Store(g)
	for {
		s := Share{}
		internet, home := wanted()
		if s.Internet = internet; home {
			s.Home = homeNets()
		}
		if old := g.share.Load(); !old.equal(s) {
			log.Printf("sharing the internet: %v, home networks: %v", s.Internet, s.Home)
			g.share.Store(&s)
		}
		own := ownAddrs()
		g.own.Store(&own)
		g.recheck()
		h.mu.Lock()
		h.share = s
		for _, a := range h.addrs() {
			if a := a.Addr(); a.Is4() && !a.IsPrivate() {
				g.outside.Store(&a)
			}
		}
		h.mu.Unlock()
		select {
		case <-h.st.done:
			g.close()
			return
		case <-h.reshare:
		case <-time.After(20 * time.Second):
		}
	}
}

func (h *hub) names() map[string]byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]byte{"hub": HubID}
	if h.name != "" {
		out[h.name] = HubID
	}
	for id, m := range h.members {
		out[m.Name] = id
	}
	return out
}

// shareFor tells a device what it may use.
func (h *hub) shareFor(l *limit) (s Share) {
	if l.reachesNet(netInternet) {
		s.Internet = h.share.Internet
	}
	if l.reachesNet(netHome) {
		s.Home = h.share.Home
	}
	return
}

// setShare is "internet on", "internet off", "home on" or "home off".
func (d *daemon) setShare(text string) error {
	what, state, _ := strings.Cut(strings.Join(strings.Fields(text), " "), " ")
	if what != netInternet && what != netHome || state != "on" && state != "off" {
		return errors.New("please say internet or home, and on or off")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hub == nil {
		return errors.New("this can only be set on the hub")
	}
	c := d.conf
	if what == netInternet {
		c.ShareInternet = state == "on"
	} else {
		c.ShareHome = state == "on"
	}
	if err := d.save(c); err != nil {
		return err
	}
	poke(d.hub.reshare)
	return nil
}

// --- DNS over connections of the gateway

func (s *nameServer) serveQuestions(c net.Conn, names func() map[string]byte) {
	buf := make([]byte, 4096)
	for {
		_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
		n, err := c.Read(buf)
		if err != nil {
			return
		}
		q := append([]byte(nil), buf[:n]...)
		select {
		case s.free <- struct{}{}:
		default:
			continue
		}
		go func() {
			defer func() { <-s.free }()
			a := s.answerWith(names, q, false)
			if len(a) > dnsMax {
				a = cut(q)
			}
			if a != nil {
				_, _ = c.Write(a)
			}
		}()
	}
}

func (s *nameServer) serveConn(c net.Conn, names func() map[string]byte) {
	for {
		_ = c.SetDeadline(time.Now().Add(15 * time.Second))
		q, err := readTCP(c)
		if err != nil {
			return
		}
		a := s.answerWith(names, q, true)
		if a == nil || writeTCP(c, a) != nil {
			return
		}
	}
}
