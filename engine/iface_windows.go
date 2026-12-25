package engine

import (
	"math/bits"
	"net"

	"golang.org/x/sys/windows"
)

// bindIface keeps the outer sockets on one network interface.
func bindIface(name string) func(uintptr) error {
	return func(fd uintptr) error { return bindTo(fd, name) }
}

func bindTo(fd uintptr, name string) error {
	n, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}
	const unicastIF = 31 // IP_UNICAST_IF and IPV6_UNICAST_IF
	h := windows.Handle(fd)
	// IPv4 wants the index in network byte order, IPv6 does not.
	v4 := windows.SetsockoptInt(h, windows.IPPROTO_IP, unicastIF, int(int32(bits.ReverseBytes32(uint32(n.Index)))))
	v6 := windows.SetsockoptInt(h, windows.IPPROTO_IPV6, unicastIF, n.Index)
	if v4 != nil && v6 != nil {
		return v4
	}
	return nil
}
