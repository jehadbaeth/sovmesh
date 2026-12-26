package engine

import (
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Needs the real interface, see packaging/test-windows.ps1.
func TestWindowsRoutes(t *testing.T) {
	name := os.Getenv("MESH_TEST_INTERFACE")
	if name == "" {
		t.Skip("only with a real interface")
	}
	there := func() bool {
		out, _ := exec.Command("netsh", "interface", "ipv4", "show", "route").CombinedOutput()
		return strings.Contains(string(out), "192.168.250.0/24")
	}
	set := routesFor(name)
	home := Routes{Home: []netip.Prefix{netip.MustParsePrefix("192.168.250.0/24")}}
	for range 2 { // the second time it replaces its own
		if err := set(home); err != nil || !there() {
			t.Fatal("no route", err)
		}
	}
	if err := set(Routes{}); err != nil || there() {
		t.Fatal("the route has stayed", err)
	}
	if set(Routes{Internet: true}) == nil {
		t.Error("the internet must be refused, see routes_windows.go")
	}
}
