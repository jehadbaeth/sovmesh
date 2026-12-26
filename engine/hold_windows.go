package engine

import (
	"errors"
	"fmt"
	"unsafe"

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
		var r windows.MibIpForwardRow2
		if err := initForward.Find(); err != nil {
			return err
		}
		_, _, _ = initForward.Call(uintptr(unsafe.Pointer(&r)))
		r.InterfaceLuid = luid
		to := (*windows.RawSockaddrInet4)(unsafe.Pointer(&r.DestinationPrefix.Prefix))
		to.Family, to.Addr = windows.AF_INET, MeshIP(byte(i)).As4()
		r.DestinationPrefix.PrefixLength = 32
		(*windows.RawSockaddrInet4)(unsafe.Pointer(&r.NextHop)).Family = windows.AF_INET
		r.Metric = 0
		if e, _, _ := addForward.Call(uintptr(unsafe.Pointer(&r))); e != 0 && !errors.Is(windows.Errno(e), windows.ERROR_OBJECT_ALREADY_EXISTS) {
			return fmt.Errorf("route to %s: %w", MeshIP(byte(i)), windows.Errno(e))
		}
	}
	return nil
}
