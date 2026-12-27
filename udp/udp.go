// Package udp carries WireGuard packets over a pair of UDP sockets, one for
// IPv4 and one for IPv6, on the same port. The same sockets can ask a STUN
// server for their external address and send single packets with a low TTL.
package udp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// Prepare is called for every new socket before it is used. It can tie the
// socket to a network interface, or keep it out of a VPN on Android.
type Prepare func(fd uintptr) error

// Txn identifies a STUN question.
type Txn [12]byte

// Bind implements conn.Bind.
type Bind struct {
	prepare Prepare

	mu     sync.RWMutex
	v4, v6 *net.UDPConn

	askMu sync.Mutex
	asked map[Txn]chan netip.AddrPort
}

func New(p Prepare) *Bind { return &Bind{prepare: p, asked: map[Txn]chan netip.AddrPort{}} }

func (b *Bind) open(network string, port int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if e := raw.Control(func(fd uintptr) {
			err = keepReceiving(fd)
			if err == nil && b.prepare != nil {
				err = b.prepare(fd)
			}
		}); e != nil {
			return e
		}
		return err
	}}
	c, err := lc.ListenPacket(context.Background(), network, ":"+strconv.Itoa(port))
	if err != nil {
		return nil, err
	}
	u := c.(*net.UDPConn)
	_ = u.SetReadBuffer(4 << 20)
	_ = u.SetWriteBuffer(4 << 20)
	return u, nil
}

// Open listens on port, or on any free port when it is 0. A machine without
// IPv6, or without IPv4, works with the other one alone.
func (b *Bind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.v4 != nil || b.v6 != nil {
		return nil, 0, conn.ErrBindAlreadyOpen
	}
	for try := 0; ; try++ {
		v4, err4 := b.open("udp4", int(port))
		at := int(port)
		if err4 == nil {
			at = v4.LocalAddr().(*net.UDPAddr).Port
		}
		v6, err6 := b.open("udp6", at)
		if err4 != nil && err6 != nil {
			return nil, 0, errors.Join(err4, err6)
		}
		if err4 == nil && errors.Is(err6, errInUse) || err6 == nil && errors.Is(err4, errInUse) {
			for _, c := range []*net.UDPConn{v4, v6} {
				if c != nil {
					c.Close()
				}
			}
			if port == 0 && try < 20 {
				continue // free for one family only, take another
			}
			return nil, 0, errors.Join(err4, err6)
		}
		var fns []conn.ReceiveFunc
		if err4 == nil {
			b.v4 = v4
			fns = append(fns, b.receive(v4))
		}
		if err6 == nil {
			b.v6 = v6
			fns = append(fns, b.receive(v6))
			at = v6.LocalAddr().(*net.UDPAddr).Port
		}
		return fns, uint16(at), nil
	}
}

// Again prepares the open sockets once more, when the network has changed.
func (b *Bind) Again() {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, c := range []*net.UDPConn{b.v4, b.v6} {
		if c == nil || b.prepare == nil {
			continue
		}
		if raw, err := c.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) { _ = b.prepare(fd) })
		}
	}
}

func (b *Bind) receive(c *net.UDPConn) conn.ReceiveFunc {
	return func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		for {
			n, from, err := c.ReadFromUDPAddrPort(bufs[0])
			if err != nil {
				return 0, err
			}
			if b.answer(bufs[0][:n]) {
				continue
			}
			sizes[0] = n
			eps[0] = &conn.StdNetEndpoint{AddrPort: netip.AddrPortFrom(from.Addr().Unmap(), from.Port())}
			return 1, nil
		}
	}
}

func (b *Bind) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var errs []error
	for _, c := range []**net.UDPConn{&b.v4, &b.v6} {
		if *c != nil {
			errs = append(errs, (*c).Close())
			*c = nil
		}
	}
	return errors.Join(errs...)
}

func (b *Bind) SetMark(uint32) error { return nil }
func (b *Bind) BatchSize() int       { return 1 }

func (b *Bind) ParseEndpoint(s string) (conn.Endpoint, error) {
	a, err := netip.ParseAddrPort(s)
	if err != nil {
		return nil, err
	}
	return &conn.StdNetEndpoint{AddrPort: a}, nil
}

func (b *Bind) Send(bufs [][]byte, ep conn.Endpoint) error {
	e, ok := ep.(*conn.StdNetEndpoint)
	if !ok {
		return conn.ErrWrongEndpointType
	}
	for _, p := range bufs {
		if err := b.SendTo(e.AddrPort, p); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bind) socket(to netip.Addr) (*net.UDPConn, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	c := b.v6
	if to.Is4() {
		c = b.v4
	}
	if c == nil {
		return nil, net.ErrClosed
	}
	return c, nil
}

// SendTo sends one packet from the shared port.
func (b *Bind) SendTo(to netip.AddrPort, p []byte) error {
	to = netip.AddrPortFrom(to.Addr().Unmap(), to.Port())
	c, err := b.socket(to.Addr())
	if err != nil {
		return err
	}
	_, err = c.WriteToUDPAddrPort(p, to)
	return err
}

// STUN, RFC 8489. Only the one question we need: which address do you see?
const (
	stunCookie  = 0x2112A442
	stunRequest = 0x0001
	stunSuccess = 0x0101
	stunXorAddr = 0x0020
)

func header(kind uint16, size int, id Txn) []byte {
	b := binary.BigEndian.AppendUint16(nil, kind)
	b = binary.BigEndian.AppendUint16(b, uint16(size))
	b = binary.BigEndian.AppendUint32(b, stunCookie)
	return append(b, id[:]...)
}

// Question makes a STUN question with a new random ID.
func Question() ([]byte, Txn) {
	var id Txn
	_, _ = rand.Read(id[:]) // never fails, see its documentation
	return header(stunRequest, 0, id), id
}

// Answer makes the answer to a question that came from the address from.
func Answer(id Txn, from netip.AddrPort) []byte {
	ip, family := from.Addr().Unmap().AsSlice(), byte(1)
	if len(ip) == 16 {
		family = 2
	}
	b := header(stunSuccess, 8+len(ip), id)
	key := b[4:20]
	b = binary.BigEndian.AppendUint16(b, stunXorAddr)
	b = binary.BigEndian.AppendUint16(b, uint16(4+len(ip)))
	b = append(b, 0, family)
	b = binary.BigEndian.AppendUint16(b, from.Port()^uint16(stunCookie>>16))
	for i, x := range ip {
		b = append(b, x^key[i])
	}
	return b
}

// Read understands both. For a question the address is not valid.
func Read(p []byte) (id Txn, seen netip.AddrPort, question, ok bool) {
	if len(p) < 20 || binary.BigEndian.Uint32(p[4:]) != stunCookie {
		return
	}
	id = Txn(p[8:20])
	switch binary.BigEndian.Uint16(p) {
	case stunRequest:
		return id, seen, true, true
	case stunSuccess:
		seen, ok = xorAddress(p)
	}
	return id, seen, false, ok
}

// Discover asks a STUN server for the external address of the shared port. The
// question is repeated until the context ends.
func (b *Bind) Discover(ctx context.Context, server netip.AddrPort) (netip.AddrPort, error) {
	q, id := Question()
	ch := make(chan netip.AddrPort, 1)
	b.askMu.Lock()
	b.asked[id] = ch
	b.askMu.Unlock()
	defer func() {
		b.askMu.Lock()
		delete(b.asked, id)
		b.askMu.Unlock()
	}()
	for wait := 500 * time.Millisecond; ; wait = min(wait*2, 2*time.Second) {
		if err := b.SendTo(server, q); err != nil {
			return netip.AddrPort{}, err
		}
		t := time.NewTimer(wait)
		select {
		case a := <-ch:
			t.Stop()
			return a, nil
		case <-ctx.Done():
			t.Stop()
			return netip.AddrPort{}, ctx.Err()
		case <-t.C:
		}
	}
}

// answer hands a STUN answer to the question it belongs to. Everything that is
// not such an answer goes on to WireGuard, whose first byte is 1 to 4 followed
// by three zeros, so the two cannot be confused.
func (b *Bind) answer(p []byte) bool {
	if len(p) < 20 || binary.BigEndian.Uint16(p) != stunSuccess || binary.BigEndian.Uint32(p[4:]) != stunCookie {
		return false
	}
	b.askMu.Lock()
	ch := b.asked[Txn(p[8:20])]
	b.askMu.Unlock()
	if a, ok := xorAddress(p); ok && ch != nil {
		select {
		case ch <- a:
		default:
		}
	}
	return true
}

func xorAddress(p []byte) (netip.AddrPort, bool) {
	key := p[4:20] // the cookie and the transaction ID
	rest := p[20:]
	if n := int(binary.BigEndian.Uint16(p[2:])); n <= len(rest) {
		rest = rest[:n]
	} else {
		return netip.AddrPort{}, false
	}
	for len(rest) >= 4 {
		kind, n := binary.BigEndian.Uint16(rest), int(binary.BigEndian.Uint16(rest[2:]))
		rest = rest[4:]
		if n > len(rest) {
			break
		}
		if v := rest[:n]; kind == stunXorAddr && (n == 8 && v[1] == 1 || n == 20 && v[1] == 2) {
			ip := make([]byte, n-4)
			for i := range ip {
				ip[i] = v[4+i] ^ key[i]
			}
			a, _ := netip.AddrFromSlice(ip)
			return netip.AddrPortFrom(a.Unmap(), binary.BigEndian.Uint16(v[2:])^uint16(stunCookie>>16)), true
		}
		rest = rest[min(len(rest), (n+3)&^3):]
	}
	return netip.AddrPort{}, false
}
