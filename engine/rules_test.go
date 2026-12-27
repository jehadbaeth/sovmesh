package engine

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLimitText(t *testing.T) {
	names := map[string]byte{"hub": 1, "media": 2, "nas": 3}
	number := func(n string) (byte, bool) { id, ok := names[n]; return id, ok }
	name := func(id byte) string {
		for n, i := range names {
			if i == id {
				return n
			}
		}
		return "?"
	}
	for _, x := range []string{"all", "none", "media", "media:8096", "media:80,443,8000-8100 nas hub:3010 internet home"} {
		l, err := parseLimit(strings.Fields(x), number)
		if err != nil || l.text(name) != x {
			t.Errorf("%q became %q, %v", x, l.text(name), err)
		}
	}
	for _, x := range []string{"", "nobody", "media:", "media:0", "media:70000", "media:9-8", "media:a", "media media", "internet:80", "all media"} {
		if l, err := parseLimit(strings.Fields(x), number); err == nil {
			t.Errorf("accepted %q as %q", x, l.text(name))
		}
	}
}

// packet makes a small packet between two devices. flags are those of TCP.
func packet(from, to, proto byte, src, dst uint16, flags byte) []byte {
	p := make([]byte, 40)
	p[0], p[9] = 0x45, proto
	binary.BigEndian.PutUint16(p[2:], 40)
	copy(p[12:], []byte{10, netMesh, 0, from, 10, netMesh, 0, to})
	binary.BigEndian.PutUint16(p[20:], src)
	binary.BigEndian.PutUint16(p[22:], dst)
	p[33] = flags
	return p
}

func TestGuard(t *testing.T) {
	const syn, ack = 2, 16
	g := &guard{}
	g.set(3, []portRange{{8096, 8096}})
	g.set(4, []portRange{})
	in := func(what string, p []byte, want bool) {
		t.Helper()
		if g.incoming(p) != want {
			t.Error(what, "should be", want)
		}
	}
	in("allowed port", packet(3, 2, 6, 50000, 8096, syn), true)
	in("another port", packet(3, 2, 6, 50000, 22, syn), false)
	in("another port with UDP", packet(3, 2, 17, 50000, 53, 0), false)
	in("a device without a limit", packet(5, 2, 6, 50000, 22, syn), true)
	in("nothing allowed", packet(4, 2, 6, 50000, 8096, syn), false)
	ping := packet(4, 2, 1, 0, 0, 0)
	ping[20] = 8
	in("ping where nothing is allowed", ping, false)
	ping[20] = 0
	in("the answer to our ping", ping, true)
	in("another protocol", packet(3, 2, 47, 0, 0, 0), false)

	in("no conversation yet", packet(3, 2, 6, 22, 40000, syn|ack), false)
	g.outgoing(packet(2, 3, 6, 40000, 22, syn))
	in("the answer", packet(3, 2, 6, 22, 40000, syn|ack), true)
	in("from another port", packet(3, 2, 6, 23, 40000, syn|ack), false)
	in("from another device", packet(4, 2, 6, 22, 40000, syn|ack), false)
	g.outgoing(packet(2, 3, 6, 22, 50001, ack))
	in("a connection from before the limit", packet(3, 2, 6, 50001, 22, ack), false)
	g.outgoing(packet(2, 3, 17, 40000, 53, 0))
	in("an answer with UDP", packet(3, 2, 17, 53, 40000, 0), true)
	first := packet(4, 2, 17, 53, 40000, 0)
	first[7] = 1 // a later piece of a packet
	in("a piece where nothing is allowed", first, false)
	g.wait.Store(true)
	in("before we know the rules", packet(5, 2, 6, 50000, 22, syn), false)
	in("but the hub", packet(1, 2, 6, 50000, 22, syn), true)
}

func TestLimitedDevice(t *testing.T) {
	t.Parallel()
	a, b, h := startMeshHub(t, loopback, loopback, nil)
	get := func(n *node, to *node) bool {
		c := n.client(1500 * time.Millisecond)
		r, err := c.Get("http://" + MeshIP(to.id).String() + "/hello")
		if err == nil {
			r.Body.Close()
		}
		return err == nil
	}
	set := func(l *limit) {
		h.mu.Lock()
		h.members[b.id].limit = l
		h.spread()
		h.mu.Unlock()
	}
	knows := func(n, o *node) bool { n.mu.Lock(); defer n.mu.Unlock(); return n.peers[o.id] != nil }
	waitFor(t, "a direct path", 30*time.Second, func() bool { return a.isDirect(b) && b.isDirect(a) })
	if !get(b, a) {
		t.Fatal("no connection at first")
	}
	set(&limit{To: []grant{{ID: a.id, Ports: []portRange{{443, 443}}}}})
	waitFor(t, "the limit", 5*time.Second, func() bool { return a.route.guard.limited[b.id].Load() != nil })
	if get(b, a) {
		t.Fatal("reached a port that is not allowed")
	}
	if !get(a, b) {
		t.Fatal("the other direction must go on")
	}
	set(&limit{To: []grant{{ID: a.id, Ports: []portRange{{80, 80}}}}})
	waitFor(t, "the allowed port", 5*time.Second, func() bool { return get(b, a) })
	set(&limit{To: []grant{}})
	waitFor(t, "the limited device to forget the other", 5*time.Second, func() bool { return knows(a, b) && !knows(b, a) && !a.isDirect(b) })
	if get(b, a) {
		t.Fatal("reached a device through the hub that is not allowed")
	}
	if !get(a, b) {
		t.Fatal("an unlimited device reaches a hidden one through the hub")
	}
	set(nil)
	waitFor(t, "a direct path again", 40*time.Second, func() bool { return a.isDirect(b) && b.isDirect(a) })
}

func TestHubGuardsOldReceivers(t *testing.T) {
	const syn = 2
	h := &hub{pages: newPages(), members: map[byte]*member{}, st: &station{route: &router{}}}
	old, now, guest := &member{}, &member{abilities: abilities}, &member{abilities: abilities, limit: &limit{To: []grant{{ID: 2, Ports: []portRange{{80, 80}}}, {ID: 3, Ports: []portRange{{80, 80}}}}}}
	old.ID, now.ID, guest.ID = 2, 3, 4
	h.members[2], h.members[3], h.members[4] = old, now, guest
	h.spread()
	if h.passing(packet(4, 3, 17, 5000, 22, 0)) {
		t.Error("relied on a receiver that has not heard of the rules yet")
	}
	h.told[3].Store(true)
	for _, c := range []struct {
		what string
		p    []byte
		want bool
	}{
		{"allowed", packet(4, 2, 6, 5000, 80, syn), true},
		{"not allowed", packet(4, 2, 6, 5000, 22, syn), false},
		{"UDP to an old receiver", packet(4, 2, 17, 5000, 22, 0), false},
		{"UDP to a new receiver, which decides", packet(4, 3, 17, 5000, 22, 0), true},
		{"a new connection to a new receiver", packet(4, 3, 6, 5000, 22, syn), false},
		{"the other way", packet(2, 4, 6, 5000, 22, syn), true},
		{"and its answer", packet(4, 2, 6, 22, 5000, syn|16), true},
		{"to a hidden device", packet(4, 9, 6, 5000, 80, syn), false},
	} {
		if h.passing(c.p) != c.want {
			t.Error(c.what, "should be", c.want)
		}
	}
	if !hides(old, guest) || !hides(guest, old) || hides(now, guest) || hides(guest, now) || hides(old, now) {
		t.Error("wrong pairs know each other")
	}
	if h.st.route.guard.limited[4].Load() == nil {
		t.Error("the hub does not guard itself")
	}
}

func TestAccessCommand(t *testing.T) {
	t.Parallel()
	d := newDaemon(t)
	if err := d.becomeHub(InitRequest{Port: freePort()}); err != nil {
		t.Fatal(err)
	}
	defer d.hub.st.stop()
	for _, n := range []string{"media", "guest"} {
		if _, err := d.manage("add", n, ""); err != nil {
			t.Fatal(err)
		}
	}
	bad := func(s string) {
		t.Helper()
		if _, err := d.manage("access", s, ""); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	bad("guest")
	bad("nobody all")
	bad("guest nobody")
	bad("guest all ends=5")
	if _, err := d.manage("access", "guest media:80 hub ends="+"4102444800", ""); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(d.status().Devices, func(v DeviceStatus) bool { return v.Name == "guest" })
	if v := d.status().Devices[i]; v.Access != "media:80 hub" || v.Ends != 4102444800 {
		t.Fatal(v)
	}
	if err := d.remove("media"); err != nil {
		t.Fatal(err)
	}
	if v := d.status().Devices[0]; v.Access != "hub" {
		t.Fatal("the rule outlived its device:", v.Access)
	}
}
