package engine

import (
	"encoding/binary"
	"net"

	"golang.org/x/sys/unix"
)

// useBBR selects the BBR congestion control for TCP connections over the mesh
// and for nothing else on the system. The usual one, CUBIC, takes each packet
// lost on mobile data for a full link. With 0.2 % loss it was half as fast.
//
// It replaces the route that the kernel made for the interface with the same
// route plus this one setting.
func useBBR(name string, id byte) error { return meshRoute(name, id, unix.RT_TABLE_MAIN, true) }

// meshRoute sets the route to the mesh in one table.
func meshRoute(name string, id byte, table int, bbr bool) error {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}
	attr := nlAttr
	self := MeshIP(id).As4()
	m := []byte{unix.AF_INET, 24, 0, 0, unix.RT_TABLE_UNSPEC, unix.RTPROT_KERNEL, unix.RT_SCOPE_LINK, unix.RTN_UNICAST, 0, 0, 0, 0}
	m = append(m, attr(unix.RTA_DST, []byte{10, netMesh, 0, 0})...)
	m = append(m, attr(unix.RTA_PREFSRC, self[:])...)
	m = append(m, attr(unix.RTA_OIF, binary.NativeEndian.AppendUint32(nil, uint32(i.Index)))...)
	m = append(m, nl32(unix.RTA_TABLE, uint32(table))...)
	if bbr {
		m = append(m, attr(unix.RTA_METRICS, attr(unix.RTAX_CC_ALGO, []byte("bbr\x00")))...)
	}
	h := binary.NativeEndian.AppendUint32(nil, uint32(16+len(m)))
	h = binary.NativeEndian.AppendUint16(h, unix.RTM_NEWROUTE)
	h = binary.NativeEndian.AppendUint16(h, unix.NLM_F_REQUEST|unix.NLM_F_ACK|unix.NLM_F_REPLACE|unix.NLM_F_CREATE)
	h = append(h, 1, 0, 0, 0, 0, 0, 0, 0) // sequence number, sender

	s, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(s)
	if err := unix.Sendto(s, append(h, m...), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	b := make([]byte, 4096)
	n, _, err := unix.Recvfrom(s, b, 0)
	if err != nil {
		return err
	}
	if n < 20 || binary.NativeEndian.Uint16(b[4:]) != unix.NLMSG_ERROR {
		return unix.EPROTO
	}
	if e := int32(binary.NativeEndian.Uint32(b[16:])); e != 0 {
		return unix.Errno(-e)
	}
	return nil
}
