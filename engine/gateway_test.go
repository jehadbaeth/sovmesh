package engine

import (
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

// A device's stack is tied directly to the gateway, without WireGuard.
func TestGatewayTCP(t *testing.T) {
	dev, n, err := builtInStack(MeshIP(2))
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	lim := &limit{To: []grant{{Net: netHome}}}
	g, err := newGateway(func(p []byte) { _, _ = dev.Write([][]byte{p}, 0) }, func(id byte) (*limit, bool) {
		return map[byte]*limit{2: nil, 3: lim}[id], id == 2 || id == 3
	}, func() map[string]byte { return map[string]byte{"tv": 9} })
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	go func() {
		bufs, sizes := [][]byte{make([]byte, 2000)}, []int{0}
		for {
			if _, err := dev.Read(bufs, sizes, 0); err != nil {
				return
			}
			g.take(append([]byte(nil), bufs[0][:sizes[0]]...))
		}
	}()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") }))
	defer srv.Close()
	get := func() (string, error) {
		c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DialContext: n.DialContext, DisableKeepAlives: true}}
		r, err := c.Get("http://192.168.5.9/")
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		return string(b), err
	}
	if _, err := get(); err == nil {
		t.Fatal("reached something that is not shared")
	}
	g.dial = func(string, string) (net.Conn, error) { return net.Dial("tcp4", srv.Listener.Addr().String()) }
	g.share.Store(&Share{Internet: true})
	if _, err := get(); err == nil {
		t.Fatal("reached a private address as if it were the internet")
	}
	g.share.Store(&Share{Home: []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}})
	if s, err := get(); err != nil || s != "hello" {
		t.Fatal(s, err)
	}
}

func TestGatewayTargets(t *testing.T) {
	l := &limit{To: []grant{{Net: netHome}}}
	g := &gateway{limits: func(id byte) (*limit, bool) { return map[byte]*limit{3: l}[id], id < 4 }}
	own := netip.MustParseAddr("203.0.113.7")
	g.outside.Store(&own)
	g.own.Store(&[]netip.Addr{})
	g.share.Store(&Share{Internet: true, Home: []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}})
	for _, c := range []struct {
		from byte
		to   string
		want bool
	}{
		{2, "192.168.5.9", true}, {3, "192.168.5.9", true}, {4, "192.168.5.9", false}, {2, "9.9.9.9", true}, {3, "9.9.9.9", false},
		{2, "192.168.6.9", false}, {2, "172.17.0.2", false}, {2, "127.0.0.1", false}, {2, "100.64.3.4", false}, {2, "169.254.1.1", false},
		{2, "224.0.0.251", false}, {2, "255.255.255.255", false}, {2, "0.0.0.0", false}, {2, "203.0.113.7", false}, {2, "10.77.0.1", false},
	} {
		if g.may(c.from, netip.AddrPortFrom(netip.MustParseAddr(c.to), 80)) != c.want {
			t.Errorf("device %d to %s should be %v", c.from, c.to, c.want)
		}
	}
}

func TestRoutesWanted(t *testing.T) {
	ap := func(s ...string) (out []netip.AddrPort) {
		for _, x := range s {
			out = append(out, netip.MustParseAddrPort(x))
		}
		return
	}
	s := Share{Internet: true, Home: []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}}
	hub := ap("192.168.5.14:1", "203.0.113.7:1", "[2001:db8:5::14]:1")
	for _, c := range []struct {
		what   string
		own    []netip.AddrPort
		public string
		home   bool
	}{
		{"elsewhere", ap("192.168.7.2:1"), "198.51.100.1:1", true},
		{"at home, seen by IPv6", ap("192.168.5.2:1", "[2001:db8:5::2]:1"), "", false},
		{"at home, seen by the public address", ap("192.168.5.2:1"), "203.0.113.7:9", false},
		{"a hotel with the same addresses", ap("192.168.5.2:1", "[2001:db8:6::2]:1"), "198.51.100.1:1", true},
	} {
		var p netip.AddrPort
		if c.public != "" {
			p = netip.MustParseAddrPort(c.public)
		}
		if r := routesWanted(Use{Home: true}, s, c.own, hub, p, netip.AddrPort{}, true); (len(r.Home) == 1) != c.home || r.Internet {
			t.Error(c.what, r)
		}
		for _, u := range []struct {
			u    Use
			near bool
		}{{Use{Home: true}, false}, {Use{Home: true, Always: true}, true}} {
			if r := routesWanted(u.u, s, c.own, hub, p, hub[0], u.near); len(r.Home) != 1 {
				t.Error(c.what, "without a proof", u, r)
			}
		}
	}
	if r := routesWanted(Use{Internet: true}, Share{}, nil, hub, netip.AddrPort{}, netip.AddrPort{}, true); !r.Internet {
		t.Error("goes past home when home stops to offer it")
	}
}

func TestStrangeHomeNetworks(t *testing.T) {
	s := Share{}
	for _, p := range []string{"0.0.0.0/0", "0.0.0.0/1", "8.8.8.8/32", "8.8.8.0/24", "10.0.0.0/8", "10.77.0.0/16", "10.76.0.0/16", "::/0", "192.168.5.0/24", "10.20.0.0/16"} {
		s.Home = append(s.Home, netip.MustParsePrefix(p))
	}
	if r := routesWanted(Use{Home: true}, s, nil, nil, netip.AddrPort{}, netip.AddrPort{}, true); len(r.Home) != 2 {
		t.Error(r.Home)
	}
}

func TestNoRoute6(t *testing.T) {
	p := make([]byte, 60)
	p[0], p[6], p[7] = 0x60, 6, 64
	binary.BigEndian.PutUint16(p[4:], 20)
	copy(p[8:], net.ParseIP("2001:db8::1"))
	copy(p[24:], net.ParseIP("2001:db8::2"))
	o := noRoute6(p)
	if len(o) != 108 || !net.IP(o[24:40]).Equal(net.ParseIP("2001:db8::1")) || o[40] != 1 || o[41] != 0 {
		t.Fatal(o)
	}
	var pseudo [40]byte
	copy(pseudo[:32], o[8:40])
	pseudo[35], pseudo[39] = byte(len(o)-40), 58
	if sum16(o[40:], uint32(sum16(pseudo[:], 0))) != 0xffff {
		t.Fatal("wrong checksum")
	}
	p[24] = 0xff
	if noRoute6(p) != nil {
		t.Fatal("answered a multicast packet")
	}
}
