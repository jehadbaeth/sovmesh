package udp

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/unix"
)

// SendToTTL sends one packet from the shared socket with its own TTL (hop
// limit for IPv6). The TTL travels as a control message, so WireGuard packets
// sent at the same time keep the normal value.
//
// A packet that expires on the way still opens the local NAT towards addr. It
// is used to keep a mapping open without a server, and to prime a mapping
// towards a peer without a packet reaching the peer's NAT too early.
func (b *Bind) SendToTTL(addr netip.AddrPort, payload []byte, ttl int) error {
	addr = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port())
	conn, err := b.socket(addr.Addr())
	if err != nil {
		return err
	}
	level, typ := unix.IPPROTO_IP, unix.IP_TTL
	if addr.Addr().Is6() {
		level, typ = unix.IPPROTO_IPV6, unix.IPV6_HOPLIMIT
	}
	oob := make([]byte, unix.CmsgSpace(4))
	h := (*unix.Cmsghdr)(unsafe.Pointer(&oob[0]))
	h.Level, h.Type = int32(level), int32(typ)
	h.SetLen(unix.CmsgLen(4))
	binary.NativeEndian.PutUint32(oob[unix.CmsgLen(0):], uint32(ttl))
	_, _, err = conn.WriteMsgUDPAddrPort(payload, oob, addr)
	return err
}
