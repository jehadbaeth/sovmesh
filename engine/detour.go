package engine

import (
	"crypto/rand"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"time"
)

// When a device wakes up, it asks all addresses of the hub at once and takes the
// first answer. While its Wi-Fi is not quite ready that can be the public
// address, although the hub is in the same network. The packets then go out to
// the provider's router and back in. So a device that is in the hub's network
// asks there again, and moves when the hub answers reliably.
//
// The question is signed, see ways.go. Another machine that has the same address
// in some hotel cannot answer it, but it could pass it on to the hub. So this is
// about speed, never about safety: WireGuard protects what is sent.

const (
	detourAsks  = 4 // all have to be answered
	detourFirst = 5 * time.Second
	detourMax   = 5 * time.Minute
)

type detour struct {
	busy  bool
	next  time.Time
	wait  time.Duration
	asked map[[8]byte]bool // true: answered
}

// shortcut sends to the new address what WireGuard still wants to send to the
// old one. An answer that was under way during the change comes from the old
// address, and WireGuard would follow it back there.
type shortcut struct {
	from, to netip.AddrPort
	until    time.Time
}

// shortWay returns the hub's address in our own network, if the one in use is a
// public one.
func shortWay(at netip.AddrPort, hub, own []netip.AddrPort) (netip.AddrPort, bool) {
	if !at.IsValid() || !at.Addr().Unmap().Is4() || at.Addr().Unmap().IsPrivate() {
		return netip.AddrPort{}, false
	}
	for _, h := range hub {
		if !h.Addr().Is4() || !h.Addr().IsPrivate() {
			continue
		}
		near, _ := h.Addr().Prefix(24)
		if slices.ContainsFunc(own, func(o netip.AddrPort) bool { return near.Contains(o.Addr().Unmap()) }) {
			return h, true
		}
	}
	return netip.AddrPort{}, false
}

// leaveDetour runs after each answer of the hub.
func (n *node) leaveDetour() {
	n.mu.Lock()
	hub := slices.Clone(n.st.HubAddrs)
	n.mu.Unlock()
	n.wayMu.Lock()
	if n.detour.busy || time.Now().Before(n.detour.next) {
		n.wayMu.Unlock()
		return
	}
	n.detour.busy, n.detour.asked = true, map[[8]byte]bool{}
	n.wayMu.Unlock()
	hk, _ := keyHex(n.st.HubKey) // never changes
	at, _ := netip.ParseAddrPort(n.endpoints()[hk])
	if v := n.bind.via.Load(); v != nil {
		at = v.to
	}
	to, ok := shortWay(at, hub, n.locals())
	if ok {
		for range detourAsks {
			var nr [8]byte
			_, _ = rand.Read(nr[:])
			n.wayMu.Lock()
			n.detour.asked[nr] = false
			n.wayMu.Unlock()
			_ = n.bind.SendTo(to, n.probeKey.sign(0, n.id, nr))
			if !n.pause(250 * time.Millisecond) {
				return
			}
		}
	}
	n.wayMu.Lock()
	good := 0
	for _, a := range n.detour.asked {
		if a {
			good++
		}
	}
	d := &n.detour
	d.busy, d.asked = false, nil
	if ok {
		// Waits longer each time, also when it has moved: it must not go back and forth.
		d.wait = min(max(2*d.wait, detourFirst), detourMax)
	} else {
		d.wait = 0
	}
	d.next = time.Now().Add(max(d.wait, detourFirst))
	n.wayMu.Unlock()
	if !ok || good < detourAsks {
		return
	}
	log.Printf("the hub is in this network, taking the short way %s instead of %s", to, at)
	n.bind.via.Store(nil)
	n.bind.short.Store(&shortcut{netip.AddrPortFrom(at.Addr().Unmap(), at.Port()), to, time.Now().Add(3 * time.Second)})
	_ = n.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\nendpoint=%s\npersistent_keepalive_interval=0\n", hk, to))
	// Changing it from 0 sends a packet at once, so the hub follows.
	_ = n.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\npersistent_keepalive_interval=%d\n", hk, n.keepalive()))
}
