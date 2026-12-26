package engine

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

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
	done := took("tun", "creating the adapter, with the driver if it is new")
	t, err := tun.CreateTUNWithRequestedGUID(name, &guid, MTU)
	done()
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
	return t, nil
}
