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
