package udp

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const errInUse = windows.WSAEADDRINUSE

// keepReceiving stops Windows from failing the next read after somebody has
// answered one of our packets with "port unreachable".
func keepReceiving(fd uintptr) error {
	var off, n uint32
	return windows.WSAIoctl(windows.Handle(fd), windows.SIO_UDP_CONNRESET, (*byte)(unsafe.Pointer(&off)), 4, nil, 0, &n, nil, 0)
}
