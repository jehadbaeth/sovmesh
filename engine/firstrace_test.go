package engine

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"
)

// reflect answers STUN binding requests with the sender's address.
func reflect4(t *testing.T) netip.AddrPort {
	t.Helper()
	c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := c.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if n < 20 {
				continue
			}
			r := append([]byte{1, 1, 0, 12}, buf[4:20]...)
			r = append(r, 0, 0x20, 0, 8, 0, 1)
			r = binary.BigEndian.AppendUint16(r, from.Port()^0x2112)
			ip := from.Addr().Unmap().As4()
			r = binary.BigEndian.AppendUint32(r, binary.BigEndian.Uint32(ip[:])^0x2112A442)
			_, _ = c.WriteToUDPAddrPort(r, from)
		}
	}()
	return c.LocalAddr().(*net.UDPAddr).AddrPort()
}

// Two devices that only have a public IPv4 learn it after the first race was
// ordered. That race must use it anyway.
func TestFirstRaceKnowsPublicAddress(t *testing.T) {
	hidden := func(uint16) []netip.AddrPort { return nil }
	for range 6 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			at := reflect4(t)
			a, b := startMeshRef(t, hidden, hidden, func() netip.AddrPort { return at })
			d := waitFor(t, "direct path", 25*time.Second, func() bool { return a.isDirect(b) && b.isDirect(a) })
			a.mu.Lock()
			nr := a.peers[3].raceNr
			a.mu.Unlock()
			t.Logf("direct %s after start, race %d", d.Round(100*time.Millisecond), nr)
			if nr != 1 {
				t.Error("the first race failed")
			}
		})
	}
}

// A device that restarts or changes networks must not wait for the end of a
// race it is no longer part of. A public address that only becomes known, or
// fails to be read once, is not a move.
func TestMoveStartsNewRace(t *testing.T) {
	ap := netip.MustParseAddrPort
	h := &hub{pages: newPages(), members: map[byte]*member{}, pairs: map[[2]byte]*pair{}, seenAt: func(byte) string { return "" },
		addrs: func() []netip.AddrPort { return nil }, reflector: func() netip.AddrPort { return netip.AddrPort{} }}
	for _, id := range []byte{2, 3} {
		h.members[id] = &member{peerInfo: peerInfo{ID: id}}
	}
	p := func() *pair { return h.pairs[[2]byte{2, 3}] }
	do := func(id byte, addr, public string) {
		q := syncRequest{Addrs: []netip.AddrPort{ap(addr)}}
		if public != "" {
			q.Public = ap(public)
		}
		if _, err := h.sync(id, q); err != nil {
			t.Fatal(err)
		}
	}
	want := func(what string, nr int) {
		t.Helper()
		if p().nr != nr {
			t.Errorf("%s: race %d, want %d", what, p().nr, nr)
		}
	}
	running := func() { p().start = time.Now().Add(-time.Second) }
	do(2, "10.0.0.2:1", "")
	do(3, "10.0.0.3:1", "")
	want("both online", 1)
	running()
	do(3, "10.0.0.3:1", "198.51.100.3:7")
	want("public address becomes known", 1)
	do(3, "10.0.0.3:1", "")
	do(3, "10.0.0.3:1", "198.51.100.3:7")
	want("public address missing once", 1)
	do(3, "10.0.0.3:2", "")
	want("restart during a race", 2)
	do(3, "10.0.0.3:3", "")
	want("restart before the race starts", 2)
	running()
	do(3, "10.0.0.3:3", "198.51.100.3:8")
	want("new public address", 3)
}

// A slow answer from the hub must not cut a connection that still works.
func TestSlowHubKeepsConnection(t *testing.T) {
	hidden := func(uint16) []netip.AddrPort { return nil }
	a, b, h := startMeshHub(t, hidden, hidden, nil)
	waitFor(t, "both online", 10*time.Second, func() bool { _, err := a.get(b, "/hello"); return err == nil })
	at := func() *attempt { a.bind.mu.Lock(); defer a.bind.mu.Unlock(); return a.bind.try[HubID] }
	before := at()
	h.mu.Lock() // the hub forwards, but no question gets an answer
	defer h.mu.Unlock()
	for s := time.Now(); time.Since(s) < 14*time.Second; time.Sleep(200 * time.Millisecond) {
		if _, err := a.get(b, "/hello"); err != nil {
			t.Fatal(err)
		}
	}
	if at() != before {
		t.Error("the working connection was replaced")
	}
}

// A device can report its old direct path once more while a race is on its way.
// That must not lead to a second race right after the first.
func TestOldReportStartsNoSecondRace(t *testing.T) {
	h := &hub{pages: newPages(), members: map[byte]*member{}, pairs: map[[2]byte]*pair{}, seenAt: func(byte) string { return "" },
		addrs: func() []netip.AddrPort { return nil }, reflector: func() netip.AddrPort { return netip.AddrPort{} }}
	for _, id := range []byte{2, 3} {
		h.members[id] = &member{peerInfo: peerInfo{ID: id}}
	}
	do := func(id byte, direct ...byte) {
		if _, err := h.sync(id, syncRequest{Direct: direct}); err != nil {
			t.Fatal(err)
		}
	}
	do(2)
	do(3)
	p := h.pairs[[2]byte{2, 3}]
	do(2, 3)
	do(3, 2) // both direct, before the race starts
	do(2)
	do(3)
	if p.nr != 1 {
		t.Fatalf("race %d before the first has started", p.nr)
	}
	p.start = time.Now().Add(-4 * time.Second)
	do(2, 3)
	do(3, 2) // the race has worked
	do(2)    // and the path breaks later
	if p.nr != 2 {
		t.Fatalf("race %d, a broken path needs a new one at once", p.nr)
	}
}
