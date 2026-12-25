// Package engine connects a person's own devices with WireGuard. One device that
// is always on is the hub, the meeting point. The others connect to it and then
// directly to each other wherever the networks between them allow it.
package engine

import (
	"fmt"
	"log"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	MTU       = 1280            // the smallest path seen carries 1452, WireGuard adds 60 to 80
	keepalive = 10              // seconds; 25 is too long for some home routers
	keepEvery = 8 * time.Second // some providers close a mapping after 15 s
	handshake = 1               // WireGuard message type: handshake initiation
)

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func mask(s string) string {
	a, err := netip.ParseAddrPort(s)
	if err != nil || a.Addr().IsPrivate() || a.Addr().IsLoopback() {
		return s
	}
	if a.Addr().Is4() {
		b := a.Addr().As4()
		return fmt.Sprintf("%d.%d.x.x:%d", b[0], b[1], a.Port())
	}
	return "[IPv6]:" + strconv.Itoa(int(a.Port()))
}

func startHub(key []byte, devices, tunName string, port int) (*station, *hub, error) {
	s, err := newStation(HubID, key, Interface(tunName), port)
	if err != nil {
		return nil, nil, err
	}
	h := newHub(s)
	for _, d := range strings.Split(devices, ",") {
		if d == "" {
			continue
		}
		p := strings.SplitN(d, "=", 3)
		if len(p) != 3 {
			return nil, nil, fmt.Errorf("bad device %q", d)
		}
		id, err := strconv.ParseUint(p[0], 10, 8)
		if err != nil {
			return nil, nil, fmt.Errorf("bad device %q", d)
		}
		if err := h.admit(Device{ID: byte(id), Name: p[1], Key: p[2]}); err != nil {
			return nil, nil, err
		}
	}
	return s, h, h.listen()
}

// holdHub keeps the hub reachable from outside. The last external address is
// kept in the file state.
func holdHub(s *station, h *hub, stun func() string, state string, port, lo, hi int) {
	var last netip.AddrPort
	if b, err := os.ReadFile(state); err == nil {
		last, _ = netip.ParseAddrPort(strings.TrimSpace(string(b)))
	}
	var public atomic.Pointer[netip.AddrPort]
	if last.IsValid() {
		public.Store(&last)
	}
	ref := holdPort(stun, s.bind.Discover, last, uint16(lo), uint16(hi), func(e netip.AddrPort, how string) {
		log.Printf("EXTERNAL %s (from %s)", e, how)
		public.Store(&e)
		_ = os.WriteFile(state, []byte(e.String()+"\n"), 0o600)
	})
	h.mu.Lock()
	h.reflector = ref
	h.block = [2]uint16{uint16(lo), uint16(hi)}
	h.addrs = func() []netip.AddrPort {
		a := localAddrs("", uint16(port))
		if p := public.Load(); p != nil {
			a = append(a, *p)
		}
		return a
	}
	h.mu.Unlock()
}
