package udp

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/unix"
)

// CanChooseInterface tells whether SendVia works on this system.
const CanChooseInterface = true

// SendVia sends one packet out of the network interface with this index,
// whatever the routing table prefers.
func (b *Bind) SendVia(to netip.AddrPort, p []byte, index int) error {
	to = netip.AddrPortFrom(to.Addr().Unmap(), to.Port())
	c, err := b.socket(to.Addr())
	if err != nil {
		return err
	}
	// in_pktinfo: index, two addresses. in6_pktinfo: address, index.
	level, typ, size, at := unix.IPPROTO_IP, unix.IP_PKTINFO, 12, 0
	if to.Addr().Is6() {
		level, typ, size, at = unix.IPPROTO_IPV6, unix.IPV6_PKTINFO, 20, 16
	}
	oob := make([]byte, unix.CmsgSpace(size))
	h := (*unix.Cmsghdr)(unsafe.Pointer(&oob[0]))
	h.Level, h.Type = int32(level), int32(typ)
	h.SetLen(unix.CmsgLen(size))
	binary.NativeEndian.PutUint32(oob[unix.CmsgLen(0)+at:], uint32(index))
	_, _, err = c.WriteMsgUDPAddrPort(p, oob, to)
	return err
}
