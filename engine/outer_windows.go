package engine

import (
	"log"
	"math"
	"math/bits"
	"net"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// With the internet through home, the default route leads into the mesh. Our own
// packets have to leave by the real network card, or they would go in circles.
// Windows has no marks as Linux has, but a socket can name its card.
//
// Only IPv4: we set no default route for IPv6.

var (
	aroundMesh atomic.Bool  // set before the routes
	outerNow   atomic.Int64 // for the log
)

func indexOf(name string) (uint32, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return 0, err
	}
	return uint32(i.Index), nil
}

// outerCard returns the card with the best way to the internet besides the mesh,
// and 0 when the system may decide. It asks the routing table, so that it is also
// right for a second program of ours, such as mesh check.
func outerCard() uint32 {
	mesh, err := indexOf("mesh0")
	if err != nil {
		return 0
	}
	var t *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(windows.AF_INET, &t); err != nil {
		return 0
	}
	defer windows.FreeMibTable(unsafe.Pointer(t))
	through := aroundMesh.Load()
	best, cost := uint32(0), uint64(math.MaxUint64)
	for _, r := range t.Rows() {
		if r.DestinationPrefix.PrefixLength != 0 {
			continue
		}
		if r.InterfaceIndex == mesh {
			through = true
			continue
		}
		i := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceIndex: r.InterfaceIndex}
		if windows.GetIpInterfaceEntry(&i) != nil || i.Connected == 0 {
			continue
		}
		if c := uint64(i.Metric) + uint64(r.Metric); c < cost {
			best, cost = r.InterfaceIndex, c
		}
	}
	if !through {
		return 0
	}
	if best == 0 {
		return 1 // the loopback interface: nowhere is better than in circles
	}
	return best
}

// markSocket is called for new sockets, and again while they are open, because
// the best card changes.
func markSocket(fd uintptr) error {
	card := outerCard()
	if old := outerNow.Swap(int64(card)); old != int64(card) {
		log.Printf("our own packets leave by network card %d, before %d (0: Windows decides)", card, old)
	}
	const unicastIF = 31 // IP_UNICAST_IF, in network byte order
	// An error means that it is a socket for IPv6.
	_ = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, unicastIF, int(int32(bits.ReverseBytes32(card))))
	return nil
}

func init() {
	// A hub on the same computer as such a device, as in our test.
	ownDial = func(_, _ string, raw syscall.RawConn) error {
		return raw.Control(func(fd uintptr) { _ = markSocket(fd) })
	}
}
