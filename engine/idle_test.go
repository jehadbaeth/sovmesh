package engine

import (
	"fmt"
	"testing"
	"time"
)

// A phone in a pocket has to be nearly silent, and awake again at once.
func TestIdlePhone(t *testing.T) {
	t.Parallel()
	hk, hp := newKey(t)
	k2, p2 := newKey(t)
	k3, p3 := newKey(t)
	hs, h, err := startHub(hk, fmt.Sprintf("2=pc=%s,3=phone=%s", p2, p3), "", 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hs.stop)
	at := loopback(hs.port())
	h.mu.Lock()
	h.addrs = loopbackOf(at)
	h.mu.Unlock()
	start := func(id byte, k []byte, sys System) *node {
		sys.Addrs = loopback
		n, err := startNodeOn(sys, k, nodeState{ID: id, HubKey: hp, HubAddrs: at}, "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.stop)
		go n.serveMesh()
		return n
	}
	pc, phone := start(2, k2, System{}), start(3, k3, System{Saving: true, restAfter: 6 * time.Second})
	waitFor(t, "direct", 15*time.Second, func() bool { return pc.isDirect(phone) && phone.isDirect(pc) })
	waitFor(t, "rest", 25*time.Second, func() bool { return !pc.isDirect(phone) && !phone.isDirect(pc) })
	time.Sleep(8 * time.Second) // the hub learns it, TCP connections close
	before, t0 := phone.bind.packets.Load(), time.Now()
	time.Sleep(20 * time.Second)
	n := phone.bind.packets.Load() - before
	t.Logf("%d packets in %s of rest", n, time.Since(t0).Round(time.Second))
	if n > 6 {
		t.Error("too many")
	}
	for id := range byte(4) {
		if id > 1 && !online(h, id) {
			t.Errorf("the hub takes device %d for offline", id)
		}
	}
	for i, from := range []*node{pc, phone} {
		to := []*node{phone, pc}[i]
		t1 := time.Now()
		if _, err := from.get(to, "/hello"); err != nil {
			t.Fatal(err)
		}
		t.Logf("first answer after %s", time.Since(t1).Round(time.Millisecond))
		if time.Since(t1) > time.Second {
			t.Error("too slow")
		}
		d := waitFor(t, "direct again", 12*time.Second, func() bool { return pc.isDirect(phone) && phone.isDirect(pc) })
		t.Logf("direct after %s", d.Round(time.Millisecond))
		if i == 0 {
			waitFor(t, "rest again", 30*time.Second, func() bool { return !pc.isDirect(phone) && !phone.isDirect(pc) })
			time.Sleep(3 * time.Second)
		}
	}
}
