package engine

import (
	"encoding/binary"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// Every node has the mesh address 10.77.0.ID. The hub has ID 1.
//
// WireGuard ties each source address to one peer, so the same address cannot
// arrive both directly and through the hub. A packet that takes the direct path
// therefore gets other addresses on the wire: source 10.78.0.ID, destination
// 10.76.0.ID. The receiver turns them back. Both paths are accepted all the
// time, and the sender alone decides which one a packet takes.
//
// One address goes up by one and the other down by one, so the IP, TCP and UDP
// checksums stay correct without being touched.
const (
	netMesh   = 77
	netDirSrc = 78
	netDirDst = 76
	netCtl    = 79 // our own traffic with the hub, never seen by the system
	HubID     = 1
	protoPing = 253 // reserved for experiments, RFC 3692
)

func MeshIP(id byte) netip.Addr { return netip.AddrFrom4([4]byte{10, netMesh, 0, id}) }

func ctlIP(id byte) netip.Addr { return netip.AddrFrom4([4]byte{10, netCtl, 0, id}) }

func inNet(b []byte, n byte) bool { return b[0] == 10 && b[1] == n && b[2] == 0 }

// router sits between WireGuard and the network stack and picks the path.
//
// Device carries the traffic of apps. It is the system's network interface or a
// built-in stack. ctl is always a built-in stack and carries our own traffic
// with the hub, so no firewall rule on the system can cut a device off.
type router struct {
	tun.Device
	ctl    tun.Device
	own    tun.Device                 // what the service itself does over the mesh address, see files.go
	dns    atomic.Pointer[nameServer] // only on phones
	me     byte
	direct [256]atomic.Bool
	onPing func(from byte) // the direct path delivers packets to us
	onPong func(from byte, id uint64)

	guard   guard                            // who may reach us, see rules.go
	gateway atomic.Pointer[gateway]          // on the hub: the way to the internet and the home network
	outside atomic.Bool                      // on a device: packets for other networks go to the hub
	no6     atomic.Bool                      // and IPv6 is stopped
	hubAt   atomic.Pointer[[]netip.AddrPort] // where our own packets go, which must not come back in
	passing func(p []byte) bool              // on the hub: whether a packet between two devices may go on

	forwarded, dropped atomic.Uint64
	app                [256]atomic.Int64  // when apps last exchanged a packet with a device, Unix ms
	sent, received     [256]atomic.Uint64 // bytes of apps
	pingNr             atomic.Uint64
	waiting            sync.Map      // ping number: chan struct{}
	onApp              func(id byte) // called when that starts after a rest
	viaHub             atomic.Int64  // when the last packet came through the hub, Unix ms

	out    chan []byte // to WireGuard
	done   chan struct{}
	closed sync.Once
}

func newRouter(app, ctl, own tun.Device, me byte) *router {
	r := &router{Device: app, ctl: ctl, own: own, me: me, out: make(chan []byte, 512), done: make(chan struct{})}
	go r.pump(app, netMesh)
	go r.pump(ctl, netCtl)
	if own != nil {
		go r.pump(own, netMesh)
	}
	return r
}

// pump moves packets from a local network stack towards WireGuard. Only packets
// from our own address to another device leave. The system also sends other
// things into an interface, such as multicast.
//
// It must not stop reading before its stack is closed. The built-in stack holds
// a lock while it waits for us to take a packet, and closing needs that lock.
func (r *router) pump(from tun.Device, network byte) {
	bufs, sizes := [][]byte{make([]byte, 65535)}, []int{0}
	for {
		if _, err := from.Read(bufs, sizes, 0); err != nil {
			return
		}
		p := append([]byte(nil), bufs[0][:sizes[0]]...)
		if d := r.dns.Load(); d != nil && network == netMesh && len(p) >= 20 && p[0]>>4 == 4 && [4]byte(p[16:20]) == NameServer.As4() {
			_, _ = d.tun.Write([][]byte{p}, 0)
			continue
		}
		if network == netMesh && len(p) >= 40 && p[0]>>4 == 6 && r.no6.Load() {
			if a := noRoute6(p); a != nil {
				_, _ = from.Write([][]byte{append(make([]byte, 16), a...)}, 16)
			}
			continue
		}
		if len(p) < 20 || p[0]>>4 != 4 || !inNet(p[12:], network) || p[15] != r.me {
			continue
		}
		if network == netMesh && r.outside.Load() && !ownNet(p[16:]) {
			if !r.leaves(p) {
				continue
			}
			r.used(HubID)
			r.sent[HubID].Add(uint64(len(p)))
			select {
			case r.out <- p:
			case <-r.done:
			}
			continue
		}
		if !inNet(p[16:], network) || p[19] == r.me {
			continue
		}
		if network == netMesh {
			if from == r.Device && fromSystem(p) {
				continue
			}
			r.guard.outgoing(p)
			r.used(p[19])
			r.sent[p[19]].Add(uint64(len(p)))
			if r.direct[p[19]].Load() {
				p[13], p[17] = netDirSrc, netDirDst
			}
		}
		select {
		case r.out <- p:
		case <-r.done: // go on reading until from is closed, see below
		}
	}
}

func (r *router) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case p := <-r.out:
		sizes[0] = copy(bufs[0][offset:], p)
		return 1, nil
	case <-r.done:
		return 0, os.ErrClosed
	}
}

// Write takes decrypted packets from WireGuard, which has already checked that
// the source address belongs to the sending peer.
func (r *router) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		p := b[offset:]
		if len(p) < 20 || p[0]>>4 != 4 {
			continue
		}
		direct := inNet(p[12:], netDirSrc) && inNet(p[16:], netDirDst)
		if direct {
			if p[19] != r.me {
				continue
			}
			if p[9] == protoPing {
				if len(p) > 20 && p[20] >= appPing {
					if r.guard.incoming(p) {
						r.appCheck(p)
					}
				} else {
					r.ping(p)
				}
				continue
			}
			p[13], p[17] = netMesh, netMesh
		} else if inNet(p[16:], netMesh) && p[19] != r.me {
			if r.me == HubID && (r.passing == nil || r.passing(p)) { // forward between two devices, drop when busy
				select {
				case r.out <- append([]byte(nil), p...):
					r.forwarded.Add(1)
				default:
					r.dropped.Add(1)
				}
			}
			continue
		}
		if r.me == HubID && inNet(p[12:], netMesh) && !ownNet(p[16:]) {
			if g := r.gateway.Load(); g != nil {
				r.received[p[15]].Add(uint64(len(p)))
				g.take(p)
			}
			continue
		}
		// Anything else stops here. The system may forward packets, so a device
		// could otherwise reach the networks behind this one.
		to := r.Device
		switch {
		case p[19] == r.me && inNet(p[12:], netMesh) && inNet(p[16:], netMesh):
			if !r.guard.incoming(p) {
				continue
			}
			if p[9] == protoPing {
				r.appCheck(p)
				continue
			}
			if r.own != nil && ownTraffic(p) {
				to = r.own
			}
		case p[19] == r.me && inNet(p[12:], netCtl) && inNet(p[16:], netCtl):
			to = r.ctl
		case r.me != HubID && r.outside.Load() && p[19] == r.me && inNet(p[16:], netMesh) && !ownNet(p[12:]):
			// WireGuard takes these addresses from the hub only.
			r.viaHub.Store(time.Now().UnixMilli())
			r.used(HubID)
			r.received[HubID].Add(uint64(len(p)))
			if r.own != nil && [4]byte(p[12:16]) == homeDNS.As4() {
				to = r.own
			}
			_, _ = to.Write([][]byte{b}, offset)
			continue
		default:
			continue
		}
		if !direct {
			r.viaHub.Store(time.Now().UnixMilli())
		}
		if to != r.ctl {
			r.used(p[15])
			r.received[p[15]].Add(uint64(len(p)))
		}
		if _, err := to.Write([][]byte{b}, offset); err != nil {
			// A single refused packet, or an interface that is down, must not
			// stop the rest.
			continue
		}
	}
	return len(bufs), nil
}

// ownNet tells whether an address is one of the mesh.
func ownNet(b []byte) bool { return b[0] == 10 && b[1] >= netDirDst && b[1] <= netCtl && b[2] == 0 }

// leaves decides whether a packet for another network goes to the hub.
func (r *router) leaves(p []byte) bool {
	d := [4]byte(p[16:20])
	if d[0] >= 224 || d[0] == 127 || d[0] == 0 || d[0] == 169 && d[1] == 254 {
		return false
	}
	if at := r.hubAt.Load(); at != nil && p[9] == 17 {
		if _, port, ok := portsOf(p); ok {
			to := netip.AddrPortFrom(netip.AddrFrom4(d), port)
			for _, a := range *at {
				if a == to { // our own packet, the system has sent it in a circle
					return false
				}
			}
		}
	}
	return true
}

// used notes that apps talk to a device. The first packet after a rest is
// reported, so that checks and direct paths wake up.
func (r *router) used(id byte) {
	now := time.Now().UnixMilli()
	if old := r.app[id].Swap(now); now-old > busyFor.Milliseconds() && r.onApp != nil {
		r.onApp(id)
	}
}

// quiet tells how long apps have not talked to a device.
func (r *router) quiet(id byte) time.Duration {
	return time.Since(time.UnixMilli(r.app[id].Load()))
}

func (r *router) ping(p []byte) {
	if len(p) < 29 {
		return
	}
	id := binary.BigEndian.Uint64(p[21:29])
	if p[20] == 0 {
		r.sendPing(p[15], 1, id)
		if r.onPing != nil {
			r.onPing(p[15])
		}
	} else if r.onPong != nil {
		r.onPong(p[15], id)
	}
}

// sendPing sends a check over the direct path only. kind 0 asks, 1 answers.
func (r *router) sendPing(to, kind byte, id uint64) { r.sendCheck(to, kind, id, true) }

func (r *router) sendCheck(to, kind byte, id uint64, direct bool) {
	src, dst := byte(netMesh), byte(netMesh)
	if direct {
		src, dst = netDirSrc, netDirDst
	}
	p := make([]byte, 29)
	p[0], p[8], p[9] = 0x45, 64, protoPing
	binary.BigEndian.PutUint16(p[2:], uint16(len(p)))
	copy(p[12:], []byte{10, src, 0, r.me, 10, dst, 0, to})
	var sum uint32
	for i := 0; i < 20; i += 2 {
		sum += uint32(binary.BigEndian.Uint16(p[i:]))
	}
	for sum>>16 != 0 {
		sum = sum&0xffff + sum>>16
	}
	binary.BigEndian.PutUint16(p[10:], ^uint16(sum))
	p[20] = kind
	binary.BigEndian.PutUint64(p[21:], id)
	select {
	case r.out <- p:
	default:
	}
}

func (r *router) Close() error {
	r.closed.Do(func() {
		close(r.done)
		if d := r.dns.Load(); d != nil {
			_ = d.tun.Close()
		}
		_ = r.ctl.Close()
		if r.own != nil {
			_ = r.own.Close()
		}
	})
	return r.Device.Close()
}
