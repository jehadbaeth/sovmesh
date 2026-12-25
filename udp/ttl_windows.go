package udp

import (
	"net/netip"
	"sync"

	"golang.org/x/sys/windows"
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
	level, opt := windows.IPPROTO_IP, windows.IP_TTL
	if addr.Addr().Is6() {
		level, opt = windows.IPPROTO_IPV6, windows.IPV6_UNICAST_HOPS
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
		if old, optErr = windows.GetsockoptInt(windows.Handle(fd), level, opt); optErr == nil {
			optErr = windows.SetsockoptInt(windows.Handle(fd), level, opt, ttl)
		}
	}); err != nil {
		return err
	}
	if optErr != nil {
		return optErr // never send with the normal TTL by accident
	}
	_, err = conn.WriteToUDPAddrPort(payload, addr)
	if e := raw.Control(func(fd uintptr) { optErr = windows.SetsockoptInt(windows.Handle(fd), level, opt, old) }); e != nil {
		return e
	}
	if optErr != nil {
		return optErr
	}
	return err
}
