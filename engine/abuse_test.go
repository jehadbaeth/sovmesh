package engine

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// What a device may try that does not mean well.

func (h *hub) limitTo(id byte, l *limit) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.members[id].limit = l
	h.spread()
}

func TestRefusingIsCheap(t *testing.T) {
	g := &guard{}
	g.set(3, []portRange{})
	gw := &gateway{limits: func(byte) (*limit, bool) { return nil, true }}
	start := time.Now()
	for i := range 300000 {
		if g.incoming(packet(3, 2, 17, uint16(i), uint16(i>>4), 0)) {
			t.Fatal("not refused")
		}
		gw.refused(3, netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 0, byte(i >> 8), byte(i)}), uint16(i)))
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatal("refusing 300000 packets took", d)
	}
	// The table of conversations may be full all the time.
	g.set(4, []portRange{})
	start = time.Now()
	for i := range 300000 {
		g.outgoing(packet(2, 4, 17, uint16(i), uint16(i>>4), 0))
	}
	if d := time.Since(start); d > 3*time.Second || len(g.flows) > maxFlows {
		t.Fatal("remembering 300000 conversations took", d, len(g.flows))
	}
}

// cutter sends the first packet of a TCP connection in two pieces, so that the
// first one does not show its flags.
type cutter struct {
	tun.Device
	rest []byte
	on   atomic.Bool
}

func (c *cutter) Read(b [][]byte, s []int, o int) (int, error) {
	if c.rest != nil {
		s[0] = copy(b[0][o:], c.rest)
		c.rest = nil
		return 1, nil
	}
	n, err := c.Device.Read(b, s, o)
	if err != nil {
		return n, err
	}
	p := b[0][o : o+s[0]]
	if c.on.Load() && len(p) > 40 && p[9] == 6 && isSYN(p) {
		two := append(append([]byte(nil), p[:20]...), p[28:]...)
		binary.BigEndian.PutUint16(two[2:], uint16(len(two)))
		binary.BigEndian.PutUint16(two[4:], 77)
		binary.BigEndian.PutUint16(two[6:], 1)
		setSum(two[:20], 10)
		binary.BigEndian.PutUint16(p[2:], 28)
		binary.BigEndian.PutUint16(p[4:], 77)
		binary.BigEndian.PutUint16(p[6:], 0x2000)
		setSum(p[:20], 10)
		s[0], c.rest = 28, two
	}
	return n, nil
}

// Two devices with limits do not know of each other. The guest must not reach
// the other one, nor find out that it is there.
func TestHiddenDevices(t *testing.T) {
	hk, hp := newKey(t)
	k2, p2 := newKey(t)
	k3, p3 := newKey(t)
	hs, h, err := startHub(hk, fmt.Sprintf("2=tv=%s,3=guest=%s", p2, p3), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer hs.stop()
	at := loopback(hs.port())
	h.mu.Lock()
	h.addrs = func() []netip.AddrPort { return at }
	h.mu.Unlock()
	h.limitTo(2, &limit{To: []grant{}})
	h.limitTo(3, &limit{To: []grant{{ID: HubID}}})
	tv, err := startNode(k2, nodeState{ID: 2, HubKey: hp, HubAddrs: at}, "", "", "", "", loopback)
	if err != nil {
		t.Fatal(err)
	}
	defer tv.stop()
	go tv.serveMesh()
	var gn *netstack.Net
	cut := &cutter{}
	g, err := startNodeOn(System{Tun: func(id byte) (tun.Device, error) {
		d, n, err := builtInStack(MeshIP(id))
		gn, cut.Device = n, d
		return cut, err
	}}, k3, nodeState{ID: 3, HubKey: hp, HubAddrs: at}, "", "", loopback)
	if err != nil {
		t.Fatal(err)
	}
	defer g.stop()
	waitFor(t, "both know the rules", 10*time.Second, func() bool {
		return !tv.route.guard.wait.Load() && !g.route.guard.wait.Load() && h.told[2].Load() && h.told[3].Load()
	})
	get := func() error {
		c := http.Client{Timeout: 1500 * time.Millisecond, Transport: &http.Transport{DialContext: gn.DialContext, DisableKeepAlives: true}}
		r, err := c.Get("http://10.77.0.2/hello")
		if err == nil {
			r.Body.Close()
		}
		return err
	}
	if get() == nil {
		t.Error("TCP reached a hidden device")
	}
	cut.on.Store(true)
	if get() == nil {
		t.Error("TCP in pieces reached a hidden device")
	}
	u, err := gn.DialUDP(nil, &net.UDPAddr{IP: MeshIP(2).AsSlice(), Port: 7})
	if err != nil {
		t.Fatal(err)
	}
	before := tv.route.received[3].Load()
	_ = u.SetDeadline(time.Now().Add(time.Second))
	_, _ = u.Write([]byte("udp from guest"))
	if n, _ := u.Read(make([]byte, 99)); n > 0 || tv.route.received[3].Load() != before {
		t.Error("UDP reached a hidden device")
	}
	if _, err := g.route.measure(2, time.Second, g.done); err == nil {
		t.Error("the guest can see that a hidden device is on")
	}
	if _, err := g.route.measure(HubID, 2*time.Second, g.done); err != nil {
		t.Error("the guest may reach the hub:", err)
	}
	// The hub may be asked by the limited device without rights only for nothing.
	if _, err := tv.route.measure(HubID, time.Second, tv.done); err == nil {
		t.Error("a device without rights gets answers from the hub")
	}
	stamp := packet(3, 1, 1, 0, 0, 0)
	stamp[20] = 13
	if hs.route.guard.incoming(stamp) {
		t.Error("ICMP timestamp passes")
	}
}

func TestHomeIsNotTheHub(t *testing.T) {
	home := []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}
	hub := netip.MustParseAddr("192.168.5.14")
	limits := map[byte]*limit{2: nil, 3: {To: []grant{{Net: netHome}}}, 4: {To: []grant{{Net: netHome}, {ID: HubID, Ports: []portRange{{8096, 8096}}}}}}
	g := &gateway{limits: func(id byte) (*limit, bool) { l, ok := limits[id]; return l, ok }}
	g.own.Store(&[]netip.Addr{hub})
	g.share.Store(&Share{Home: home})
	for _, c := range []struct {
		from byte
		port uint16
		want bool
	}{{2, 22, true}, {2, 0, true}, {3, 22, false}, {3, 0, false}, {4, 22, false}, {4, 8096, true}, {4, 0, true}} {
		if g.may(c.from, netip.AddrPortFrom(hub, c.port)) != c.want {
			t.Errorf("device %d to port %d of the hub should be %v", c.from, c.port, c.want)
		}
	}
	if !g.may(3, netip.MustParseAddrPort("192.168.5.20:22")) {
		t.Error("the rest of the home network has to work")
	}
}

func TestOpenConnectionsEnd(t *testing.T) {
	g := &gateway{}
	l := &limit{To: []grant{{Net: netHome}}}
	g.limits = func(id byte) (*limit, bool) { return l, true }
	g.own.Store(&[]netip.Addr{})
	g.share.Store(&Share{Home: []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}})
	ended := false
	defer g.keep(3, netip.MustParseAddrPort("192.168.5.9:80"), func() { ended = true })()
	if g.recheck(); ended {
		t.Fatal("ended an allowed connection")
	}
	l = &limit{}
	if g.recheck(); !ended {
		t.Fatal("the connection has survived")
	}
}

func TestForeignKey(t *testing.T) {
	d := newDaemon(t)
	if err := d.becomeHub(InitRequest{Port: freePort()}); err != nil {
		t.Fatal(err)
	}
	defer d.hub.st.stop()
	port := uint16(d.conf.Port)
	d.hub.mu.Lock()
	d.hub.addrs = func() []netip.AddrPort { return loopback(port) }
	d.hub.mu.Unlock()
	c, err := d.add("laptop")
	if err != nil {
		t.Fatal(err)
	}
	v := newDaemon(t)
	v.sys.Addrs = loopback
	if err := v.join(c); err != nil {
		t.Fatal(err)
	}
	defer v.node.stop()
	waitFor(t, "laptop online", 10*time.Second, func() bool { return v.status().HubOK })
	text, err := d.add("guest")
	if err != nil {
		t.Fatal(err)
	}
	x, _ := parseCode(text)
	s, err := newStation(x.id, x.key(), System{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	hubKey := publicKey(must(d.loadKey()))
	hk, _ := keyHex(hubKey)
	s.bind.set(HubID, &attempt{now: x.addrs})
	if err := s.dev.IpcSet(fmt.Sprintf("public_key=%s\nendpoint=%s\nallowed_ip=%s/32\n", hk, unknownEndpoint(HubID), ctlIP(HubID))); err != nil {
		t.Fatal(err)
	}
	cl := &http.Client{Timeout: 7 * time.Second, Transport: &http.Transport{DialContext: s.ctl.DialContext}}
	for _, key := range []string{v.status().Key, hubKey} {
		body, _ := json.Marshal(map[string]string{"key": key})
		r, err := cl.Post("http://"+ctlIP(HubID).String()+"/join", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if r.Body.Close(); r.StatusCode != http.StatusForbidden {
			t.Fatal("a key that is in use was taken:", r.Status)
		}
	}
	// Somebody with a code can hold only a few connections.
	open := 0
	for range 3 * connsEach {
		c, err := s.ctl.DialTCP(&net.TCPAddr{IP: ctlIP(HubID).AsSlice(), Port: 80})
		if err != nil {
			continue
		}
		defer c.Close()
		_, _ = io.WriteString(c, "POST /sync HTTP/1.1\r\n")
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err != nil {
			if t, ok := err.(net.Error); ok && t.Timeout() {
				open++
			}
		}
	}
	if open > connsEach {
		t.Error("connections of one device:", open)
	}
	if time.Sleep(time.Second); !v.status().HubOK {
		t.Error("the laptop has lost the hub")
	}
}

// Everything a device tells about itself is passed on to the others.
func TestNoise(t *testing.T) {
	h := &hub{pages: newPages(), members: map[byte]*member{2: {peerInfo: peerInfo{ID: 2, Name: "pc"}}, 3: {peerInfo: peerInfo{ID: 3, Name: "x"}}}, pairs: map[[2]byte]*pair{},
		st: &station{}, reshare: make(chan struct{}, 1), seenAt: func(byte) string { return "" }, reflector: func() (a netip.AddrPort) { return }, addrs: func() []netip.AddrPort { return nil }, keepCards: func(byte, []string) {}}
	hk, _ := newKey(t)
	s, err := newStation(HubID, hk, System{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	h.st = s
	writes := 0
	h.about = func(byte, About) { writes++ }
	for i := range 50 {
		q := syncRequest{About: About{OS: fmt.Sprint("Linux ", i)}, Can: []string{"<<<<<<<<", "rules", "future2", string(make([]byte, 9000))},
			Addrs: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:5"), netip.MustParseAddrPort("224.0.0.1:5"), netip.MustParseAddrPort("10.77.0.1:80"), netip.MustParseAddrPort("192.168.1.2:5")}}
		if _, err := h.sync(3, q); err != nil {
			t.Fatal(err)
		}
	}
	m := h.members[3]
	if writes != 1 || len(m.abilities) != 2 || len(m.Addrs) != 1 {
		t.Error(writes, m.abilities, m.Addrs)
	}
}

// freePort is for tests that need to know the port before.
func freePort() int {
	c, err := net.ListenUDP("udp", nil)
	if err != nil {
		panic(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func TestOneUserCannotTakeTheSocket(t *testing.T) {
	l, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Skip(err)
	}
	d := &daemon{dir: t.TempDir()}
	go d.serve(l)
	defer l.Close()
	closed := 0
	for i := range maxCalls + 50 {
		c, err := net.Dial("unix", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(map[bool]time.Duration{true: 5 * time.Millisecond, false: 2 * time.Second}[i < maxCalls]))
		if _, err := c.Read(make([]byte, 1)); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			closed++
		}
	}
	// Windows does not always tell the client about a connection that was closed in
	// the moment it was opened. The service has closed it all the same.
	unseen := 0
	if runtime.GOOS == "windows" {
		unseen = 5
	}
	if closed > 50 || closed < 50-unseen {
		t.Errorf("%d were closed, not 50", closed)
	}
}
