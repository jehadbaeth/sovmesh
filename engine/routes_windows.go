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

// ReleaseMesh removes everything that would stay after the end of the program.
// The routes and name servers disappear with the interface.
func ReleaseMesh() {
	if err := unblock(); err != nil {
		detail("routes", "removing the block: %v", err)
	}
}

// Nobody else removes our filters, there is nothing like "flush" on Linux.
func stillBlocked() bool { return true }

// everywhere is the default route, and once more in halves. Those win against the
// default route of any other card, and Windows believes that there is internet
// only when it sees the whole one.
var everywhere = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1"), netip.MustParsePrefix("0.0.0.0/0")}

// throughHome sends everything into the mesh, or nothing any more. IPv6 needs no
// route: the block refuses it, and programs then take IPv4 at once.
func throughHome(name string, on bool, again func(), netsh func(...string) error) error {
	luid, err := luidOf(name)
	if !on {
		aroundMesh.Store(false)
		if err == nil {
			for _, p := range everywhere {
				_ = changeRoute(deleteForward, luid, p) // an error means that there is none
			}
			err = netsh("set", "dnsservers", "name="+name, "source=static", "address=none")
			_, _, _ = flushNames.Call()
		}
		if again != nil {
			again()
		}
		return errors.Join(err, unblock())
	}
	if err != nil {
		return err
	}
	// First the block, so that nothing leaves while the rest changes.
	if err := block(name); err != nil {
		return err
	}
	aroundMesh.Store(true)
	if again != nil {
		again()
	}
	for _, p := range everywhere {
		if err := changeRoute(addForward, luid, p); err != nil {
			return err
		}
	}
	err = netsh("set", "dnsservers", "name="+name, "source=static", "address="+NameServer.String(), "register=none", "validate=no")
	_, _, _ = flushNames.Call()
	return err
}

// routesFor returns the function that sets the routes of this system.
func routesFor(name string) func(Routes) error {
	var mu sync.Mutex
	var now []netip.Prefix
	through := true // perhaps, from a service that has crashed
	return func(r Routes) error {
		mu.Lock()
		defer mu.Unlock()
		sys, err := windows.GetSystemDirectory()
		if err != nil {
			return err
		}
		run := func(args ...string) error {
			out, err := exec.Command(filepath.Join(sys, "netsh.exe"), append([]string{"interface", "ipv4"}, args...)...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("netsh %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
			}
			return nil
		}
		netsh := func(verb string, p netip.Prefix) error {
			args := []string{verb, "route", "prefix=" + p.String(), "interface=" + name, "store=active"}
			if verb == "add" { // delete refuses it
				args = append(args, "metric=1")
			}
			return run(args...)
		}
		if r.Internet || through {
			through = true
			if err := throughHome(name, r.Internet, r.again, run); err != nil {
				if r.Internet {
					return err
				}
				detail("routes", "back to the usual way: %v", err)
			}
			through = r.Internet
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
				if ip, ok := netip.AddrFromSlice(s.Address.IP()); ok && !strings.HasPrefix(ip.String(), "fec0:") && ip.Unmap() != NameServer {
					out = append(out, netip.AddrPortFrom(ip.Unmap(), 53))
				}
			}
		}
		return
	}
	return
}
