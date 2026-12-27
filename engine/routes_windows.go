package engine

import (
	"errors"
	"fmt"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func markSocket(uintptr) error { return nil }

// ReleaseMesh has nothing to do: here all routes disappear with the interface.
func ReleaseMesh() {}

func stillBlocked() bool { return true }

// routesFor sets routes to the home networks. The internet is refused in
// setUse: our own packets, IPv6 and DNS would need more than a route.
func routesFor(name string) func(Routes) error {
	var mu sync.Mutex
	var now []netip.Prefix
	return func(r Routes) error {
		mu.Lock()
		defer mu.Unlock()
		if r.Internet {
			return errors.New("on Windows the internet cannot go through home yet")
		}
		sys, err := windows.GetSystemDirectory()
		if err != nil {
			return err
		}
		netsh := func(verb string, p netip.Prefix) error {
			args := []string{"interface", "ipv4", verb, "route", "prefix=" + p.String(), "interface=" + name, "store=active"}
			if verb == "add" { // delete refuses it
				args = append(args, "metric=1")
			}
			out, err := exec.Command(filepath.Join(sys, "netsh.exe"), args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("netsh %s route %s: %w: %s", verb, p, err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		for _, p := range now {
			if err := netsh("delete", p); err != nil {
				detail("routes", "%v", err) // the interface may be gone already
			}
		}
		now = nil
		for _, p := range r.Home {
			_ = netsh("delete", p) // from a service that has crashed
			if err := netsh("add", p); err != nil {
				return err
			}
			now = append(now, p)
		}
		return nil
	}
}

// systemServers asks Windows for its name servers.
func systemServers() (out []netip.AddrPort) {
	size := uint32(32 << 10)
	for range 3 {
		b := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&b[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, first, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return
		}
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp {
				continue
			}
			for s := a.FirstDnsServerAddress; s != nil; s = s.Next {
				if ip, ok := netip.AddrFromSlice(s.Address.IP()); ok && !strings.HasPrefix(ip.String(), "fec0:") && ip.Unmap().IsValid() {
					out = append(out, netip.AddrPortFrom(ip.Unmap(), 53))
				}
			}
		}
		return
	}
	return
}
