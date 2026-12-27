package udp

import (
	"net/netip"
	"sync"

	"golang.org/x/sys/unix"
)

var ttlMu sync.Mutex

// SendToTTL sends one packet with its own TTL, see ttl_linux.go. Here the TTL
// is a setting of the socket, changed for the moment of this one packet. A
// packet sent by another goroutine in that moment gets the low TTL too and is
// lost. WireGuard and the protocols above it cope with a single lost packet.
func (b *Bind) SendToTTL(addr netip.AddrPort, payload []byte, ttl int) error {
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	conn, err := b.socket(addr.Addr())
	if err != nil {
		return err
	}
	level, opt := unix.IPPROTO_IP, unix.IP_TTL
	if addr.Addr().Is6() {
		level, opt = unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	ttlMu.Lock()
	defer ttlMu.Unlock()
	var old int
	var optErr error
	if err := raw.Control(func(fd uintptr) {
		if old, optErr = unix.GetsockoptInt(int(fd), level, opt); optErr == nil {
			optErr = unix.SetsockoptInt(int(fd), level, opt, ttl)
		}
	}); err != nil {
		return err
	}
	if optErr != nil {
		return optErr // never send with the normal TTL by accident
	}
	_, err = conn.WriteToUDPAddrPort(payload, addr)
	if e := raw.Control(func(fd uintptr) { optErr = unix.SetsockoptInt(int(fd), level, opt, old) }); e != nil {
		return e
	}
	if optErr != nil {
		return optErr
	}
	return err
}
