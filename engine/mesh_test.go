package engine

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"
)

func newKey(t *testing.T) ([]byte, string) {
	t.Helper()
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	p, err := curve25519.X25519(k, curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	return k, base64.StdEncoding.EncodeToString(p)
}

func waitFor(t *testing.T, what string, d time.Duration, ok func() bool) time.Duration {
	t.Helper()
	for s := time.Now(); time.Since(s) < d; time.Sleep(20 * time.Millisecond) {
		if ok() {
			return time.Since(s)
		}
	}
	t.Fatalf("timeout: %s", what)
	return 0
}

// Moving a packet to the direct addresses must not change any checksum.
func TestDirectAddressesKeepChecksum(t *testing.T) {
	sum := func(b []byte) (s uint32) {
		for i := 0; i < len(b); i += 2 {
			s += uint32(binary.BigEndian.Uint16(b[i:]))
		}
		return
	}
	mesh := []byte{10, netMesh, 0, 2, 10, netMesh, 0, 3}
	direct := []byte{10, netDirSrc, 0, 2, 10, netDirDst, 0, 3}
	if sum(mesh) != sum(direct) {
		t.Fatal("checksums differ")
	}
}

func loopback(port uint16) []netip.AddrPort {
	return []netip.AddrPort{netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port)}
}

// startMesh runs a hub and two devices on this machine.
func startMesh(t *testing.T) (a, b *node) { return startMeshWith(t, loopback, loopback) }

func startMeshWith(t *testing.T, addrsA, addrsB func(uint16) []netip.AddrPort) (a, b *node) {
	return startMeshRef(t, addrsA, addrsB, nil)
}

func startMeshRef(t *testing.T, addrsA, addrsB func(uint16) []netip.AddrPort, reflector func() netip.AddrPort) (a, b *node) {
	a, b, _ = startMeshHub(t, addrsA, addrsB, reflector)
	return
}

func startMeshHub(t *testing.T, addrsA, addrsB func(uint16) []netip.AddrPort, reflector func() netip.AddrPort) (*node, *node, *hub) {
	t.Helper()
	hk, hp := newKey(t)
	k2, p2 := newKey(t)
	k3, p3 := newKey(t)
	hs, h, err := startHub(hk, fmt.Sprintf("2=a=%s,3=b=%s", p2, p3), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	hubAt := loopback(hs.port())
	h.mu.Lock()
	h.addrs = func() []netip.AddrPort { return hubAt }
	if reflector != nil {
		h.reflector = reflector
	}
	h.mu.Unlock()
	start := func(id byte, k []byte, addrs func(uint16) []netip.AddrPort) *node {
		n, err := startNode(k, nodeState{ID: id, HubKey: hp, HubAddrs: hubAt}, "", "", "", "", addrs)
		if err != nil {
			t.Fatal(err)
		}
		go n.serveMesh()
		t.Cleanup(n.stop)
		return n
	}
	t.Cleanup(hs.stop)
	return start(2, k2, addrsA), start(3, k3, addrsB), h
}

func loopbackOf(a []netip.AddrPort) func() []netip.AddrPort {
	return func() []netip.AddrPort { return a }
}

func online(h *hub, id byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.members[id] != nil && time.Since(h.members[id].seen) < onlineFor
}

func (n *node) isDirect(to *node) bool { return n.route.direct[to.id].Load() }

func (n *node) get(to *node, what string) (int64, error) {
	r, err := n.client(20 * time.Second).Get("http://" + MeshIP(to.id).String() + what)
	if err != nil {
		return 0, err
	}
	defer r.Body.Close()
	return io.Copy(io.Discard, r.Body)
}

func TestMeshHubDirectAndBack(t *testing.T) {
	a, b := startMesh(t)
	waitFor(t, "traffic through the hub", 10*time.Second, func() bool { _, err := a.get(b, "/hello"); return err == nil })
	if a.isDirect(b) {
		t.Error("expected the first answer through the hub")
	}
	s := time.Now()
	if n, err := a.get(b, "/bulk"); err != nil || n != 8<<20 {
		t.Fatal("download", n, err)
	}
	t.Logf("8 MB in %s, direct path %v", time.Since(s), a.isDirect(b))
	both := func() bool { return a.isDirect(b) && b.isDirect(a) }
	waitFor(t, "direct path", 8*time.Second, both)
	s = time.Now()
	if n, err := a.get(b, "/bulk"); err != nil || n != 8<<20 {
		t.Fatal("direct download", n, err)
	}
	t.Logf("8 MB in %s, direct path %v", time.Since(s), a.isDirect(b))

	// One TCP connection has to survive every change of path.
	l, err := b.net.ListenTCP(&net.TCPAddr{Port: 7})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if c, err := l.Accept(); err == nil {
			_, _ = io.Copy(c, c)
		}
	}()
	c, err := a.net.Dial("tcp", MeshIP(3).String()+":7")
	if err != nil {
		t.Fatal(err)
	}
	stop, result := make(chan struct{}), make(chan error, 1)
	var count int
	var gap time.Duration
	go func() {
		buf := make([]byte, 8)
		for i := uint64(0); ; i++ {
			select {
			case <-stop:
				result <- nil
				return
			default:
			}
			binary.BigEndian.PutUint64(buf, i)
			t0 := time.Now()
			_ = c.SetDeadline(t0.Add(15 * time.Second))
			if _, err := c.Write(buf); err != nil {
				result <- err
				return
			}
			if _, err := io.ReadFull(c, buf); err != nil || binary.BigEndian.Uint64(buf) != i {
				result <- fmt.Errorf("answer %d: %v", i, err)
				return
			}
			gap = max(gap, time.Since(t0))
			count++
			time.Sleep(20 * time.Millisecond)
		}
	}()
	time.Sleep(200 * time.Millisecond)
	ports := map[uint16]bool{a.port(): true, b.port(): true}
	cut := func(to netip.AddrPort) bool { return ports[to.Port()] }
	a.bind.blocked.Store(&cut)
	b.bind.blocked.Store(&cut)
	t.Log("left the dead path after", waitFor(t, "back to the hub", 5*time.Second, func() bool { return !a.isDirect(b) && !b.isDirect(a) }))
	time.Sleep(4 * time.Second)
	a.bind.blocked.Store(nil)
	b.bind.blocked.Store(nil)
	t.Log("direct again after", waitFor(t, "direct path again", 40*time.Second, both))
	time.Sleep(300 * time.Millisecond)
	close(stop)
	if err := <-result; err != nil {
		t.Fatal("connection broke: ", err)
	}
	t.Logf("one connection, %d answers, longest wait %s", count, gap)
}

// Only the first copy of a handshake may reach WireGuard.
func TestRepeatedHandshake(t *testing.T) {
	b := newPathBind(nil)
	p := make([]byte, 148)
	p[0] = handshake
	q := append([]byte(nil), p...)
	q[9] = 1
	data := make([]byte, 148)
	data[0] = 4
	if b.repeated(p) || !b.repeated(p) || b.repeated(q) || b.repeated(data) || b.repeated(data) {
		t.Fatal("wrong packets filtered")
	}
}

// A large download has to finish when its path dies in the middle.
func TestDownloadSurvivesPathLoss(t *testing.T) {
	a, b := startMesh(t)
	waitFor(t, "direct path", 15*time.Second, func() bool { return a.isDirect(b) && b.isDirect(a) })
	ports := map[uint16]bool{a.port(): true, b.port(): true}
	cut := func(to netip.AddrPort) bool { return ports[to.Port()] }
	time.AfterFunc(20*time.Millisecond, func() { a.bind.blocked.Store(&cut); b.bind.blocked.Store(&cut) })
	s := time.Now()
	if n, err := a.get(b, "/bulk"); err != nil || n != 8<<20 {
		t.Fatal(n, err)
	}
	t.Logf("8 MB in %s, direct path at the end: %v", time.Since(s), a.isDirect(b))
}

// An address nobody announced has to be found through the other side's opener.
func TestLearnsUnannouncedAddress(t *testing.T) {
	hidden := func(uint16) []netip.AddrPort { return nil }
	for _, hideInitiator := range []bool{true, false} {
		a, b := startMeshWith(t, hidden, loopback)
		if !hideInitiator {
			a, b = startMeshWith(t, loopback, hidden)
		}
		waitFor(t, "direct path", 15*time.Second, func() bool { return a.isDirect(b) && b.isDirect(a) })
	}
}

// The very first race has to work, not only the second one.
func TestFirstRace(t *testing.T) {
	for i := range 16 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			time.Sleep(time.Duration(i) * 37 * time.Millisecond)
			a, b := startMesh(t)
			waitFor(t, "direct path", 15*time.Second, func() bool { return a.isDirect(b) && b.isDirect(a) })
			a.mu.Lock()
			defer a.mu.Unlock()
			if p := a.peers[3]; p.raceNr != 1 || p.failed != 0 {
				t.Errorf("needed %d races, %d count as failed", p.raceNr, p.failed)
			}
			t.Log("direct", a.peers[3].upAfter)
		})
	}
}

// A device that is not on the hub's list must not get in.
func TestHubRejectsUnknownDevice(t *testing.T) {
	hk, hp := newKey(t)
	_, p2 := newKey(t)
	bad, _ := newKey(t)
	hs, _, err := startHub(hk, "2=a="+p2, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	n, err := startNode(bad, nodeState{ID: 2, HubKey: hp, HubAddrs: loopback(hs.port())}, "", "", "", "", loopback)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(6 * time.Second)
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.synced.IsZero() {
		t.Fatal("unknown key was accepted")
	}
}
