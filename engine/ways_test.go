package engine

import (
	"net/netip"
	"testing"
	"time"
)

func stats(ok, lost int, rtt time.Duration) *wayStats {
	s := &wayStats{rtt: rtt}
	for i := range lost {
		s.add(false)
		for range ok / lost {
			s.add(true)
		}
		_ = i
	}
	for len(s.results) < ok+lost {
		s.add(true)
	}
	return s
}

func TestBetterWay(t *testing.T) {
	const ms = time.Millisecond
	dead := stats(100, 0, 2*ms)
	for range 3 {
		dead.add(false)
	}
	for _, c := range []struct {
		name       string
		now, other *wayStats
		change     bool
	}{
		{"equal", stats(100, 0, 2*ms), stats(100, 0, 1*ms), false},
		{"two lost packets are chance", stats(100, 2, 2*ms), stats(100, 0, 2*ms), false},
		{"five percent loss", stats(100, 5, 2*ms), stats(100, 0, 2*ms), true},
		{"both lose", stats(100, 5, 2*ms), stats(100, 5, 2*ms), false},
		{"little loss, but the other one is mobile data", stats(100, 3, 2*ms), stats(100, 0, 60*ms), false},
		{"mobile data, and a cable appears", stats(100, 0, 60*ms), stats(30, 0, 2*ms), true},
		{"other one hardly known", stats(100, 5, 2*ms), stats(5, 0, 2*ms), false},
		{"silent", dead, stats(5, 0, 60*ms), true},
		{"both silent", dead, dead, false},
	} {
		a, b := way{netip.AddrPort{}, 1}, way{netip.AddrPort{}, 2}
		if w, ok := better(map[way]*wayStats{a: c.now, b: c.other}, a); ok != c.change || ok && w != b {
			t.Errorf("%s: change %v", c.name, ok)
		}
	}
}

func TestProbeSignature(t *testing.T) {
	a, pa := newKey(t)
	b, pb := newKey(t)
	x, _ := newProbeKey(a, pb)
	y, _ := newProbeKey(b, pa)
	p := x.sign(0, 2, [8]byte{1})
	if len(p) != probeSize || !y.valid(p) {
		t.Fatal("the hub does not accept a good probe")
	}
	for i := range p {
		q := append([]byte(nil), p...)
		q[i] ^= 1
		if i > 0 && y.valid(q) {
			t.Fatal("changed probe accepted", i)
		}
	}
}

func TestShortWay(t *testing.T) {
	ap := func(s ...string) (out []netip.AddrPort) {
		for _, x := range s {
			out = append(out, netip.MustParseAddrPort(x))
		}
		return
	}
	hub := ap("[2001:db8::14]:1", "192.168.5.14:1", "203.0.113.7:9")
	for _, c := range []struct {
		what, at string
		own      []netip.AddrPort
		want     bool
	}{
		{"at home over the public address", "203.0.113.7:9", ap("192.168.5.2:5"), true},
		{"already short", "192.168.5.14:1", ap("192.168.5.2:5"), false},
		{"IPv6 stays inside anyway", "[2001:db8::14]:1", ap("192.168.5.2:5"), false},
		{"somewhere else", "203.0.113.7:9", ap("192.168.7.2:5", "[2001:db8:7::2]:5"), false},
		{"mobile data", "203.0.113.7:9", ap("10.1.2.3:5"), false},
	} {
		got, ok := shortWay(netip.MustParseAddrPort(c.at), hub, c.own)
		if ok != c.want || ok && got != hub[1] {
			t.Errorf("%s: %v %v", c.what, got, ok)
		}
	}
	if _, ok := shortWay(netip.AddrPort{}, hub, nil); ok {
		t.Error("no endpoint yet")
	}
}
