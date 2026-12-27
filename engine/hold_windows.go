package engine

import (
	"net/netip"

	"golang.org/x/sys/windows"
)

var (
	ipHelper    = windows.NewLazySystemDLL("iphlpapi.dll")
	initForward = ipHelper.NewProc("InitializeIpForwardEntry")
	addForward  = ipHelper.NewProc("CreateIpForwardEntry2")
)

// holdMesh gives every address of the mesh a route of its own. A Wi-Fi can hand
// out a route to 10.77.0.1, which would win against ours for the whole network,
// and then answer as the hub. Between two equally exact routes the metric
// decides, and nothing is lower than ours.
//
// The routes disappear with the interface.
func holdMesh(luid uint64, id byte) error {
	for i := 1; i < 255; i++ {
		if byte(i) == id {
			continue // Windows has made that one
		}
		if err := changeRoute(addForward, luid, netip.PrefixFrom(MeshIP(byte(i)), 32)); err != nil {
			return err
		}
	}
	return nil
}
