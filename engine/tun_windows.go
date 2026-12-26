package engine

import (
	"fmt"
	"log"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/tun"
)

// openTun creates the interface with the Wintun driver. It needs administrator
// rights and wintun.dll next to the program. The interface disappears when the
// program ends.
func openTun(name string, id byte) (tun.Device, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, fmt.Errorf("creating the network interface needs administrator rights")
	}
	// Without this check a missing file crashes the program.
	dll, err := windows.LoadLibraryEx("wintun.dll", 0, windows.LOAD_LIBRARY_SEARCH_APPLICATION_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		return nil, fmt.Errorf("wintun.dll has to be next to the program: %w", err)
	}
	defer windows.FreeLibrary(dll)
	tun.WintunTunnelType = "Mesh"
	// Always the same ID, or Windows sees a new network at every start.
	guid := windows.GUID{Data1: 0x7d0c5b1e, Data2: 0x3a52, Data3: 0x4c8f, Data4: [8]byte{0x9b, 0x61, 0x2e, 0x8a, 0x40, 0xd7, 0x13, id}}
	// After an update Windows may still be removing the adapter of the old
	// program. Creating it then fails after 15 s with "already exists".
	for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(100 * time.Millisecond) {
		if _, err := net.InterfaceByName(name); err != nil {
			break
		}
		detail("tun", "the old adapter is still there")
	}
	var t tun.Device
	for try := 1; ; try++ {
		done := took("tun", "creating the adapter, with the driver if it is new")
		t, err = tun.CreateTUNWithRequestedGUID(name, &guid, MTU)
		done()
		if err == nil || try == 3 {
			break
		}
		log.Printf("the adapter could not be created, trying again: %v", err)
		time.Sleep(time.Second)
	}
	if err != nil {
		return nil, err
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Close()
		return nil, err
	}
	for _, a := range [][]string{
		{"interface", "ipv4", "set", "address", "name=" + name, "source=static", "address=" + MeshIP(id).String(), "mask=255.255.255.0", "store=active"},
		{"interface", "ipv4", "set", "interface", "interface=" + name, "metric=1", "store=active"},
		{"interface", "ipv4", "set", "subinterface", name, fmt.Sprintf("mtu=%d", MTU), "store=active"},
	} {
		done := took("tun", "netsh "+a[3])
		out, err := exec.Command(filepath.Join(sys, "netsh.exe"), a...).CombinedOutput()
		done()
		if err != nil {
			t.Close()
			return nil, fmt.Errorf("netsh %s: %w: %s", strings.Join(a, " "), err, strings.TrimSpace(string(out)))
		}
	}
	hold := took("tun", "routes to the mesh")
	defer hold()
	if n, ok := t.(*tun.NativeTun); ok {
		err = holdMesh(n.LUID(), id)
	}
	if err != nil {
		t.Close()
		return nil, fmt.Errorf("the addresses of the mesh cannot be protected: %w", err)
	}
	return t, nil
}
