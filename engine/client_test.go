package engine

import (
	"net/netip"
	"runtime"
	"testing"
	"time"
)

// An app switches the connection on and off all day.
func TestClientStartsAndStops(t *testing.T) {
	hd := newDaemon(t)
	if err := hd.becomeHub(InitRequest{Port: freePort()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hd.hub.st.stop)
	port := uint16(hd.conf.Port)
	hd.hub.mu.Lock()
	hd.hub.addrs = func() []netip.AddrPort { return loopback(port) }
	hd.hub.mu.Unlock()
	code, err := hd.add("phone")
	if err != nil {
		t.Fatal(err)
	}
	prepared := 0
	c := NewClient(t.TempDir(), System{Addrs: loopback, Prepare: func(uintptr) error { prepared++; return nil }})
	if c.Start() == nil || c.Address() != "" {
		t.Fatal("started without joining")
	}
	if err := c.Join(code); err != nil {
		t.Fatal(err)
	}
	if c.Address() != "10.77.0.2" || c.Status().Role != "none" || c.Join(code) == nil {
		t.Fatal(c.Address(), c.Status())
	}
	before := 0
	for i := range 4 {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "connected", 10*time.Second, func() bool { return c.Status().HubOK })
		c.NetworkChanged()
		time.Sleep(500 * time.Millisecond)
		c.Stop()
		time.Sleep(1500 * time.Millisecond)
		if n := runtime.NumGoroutine(); i == 0 {
			before = n
		} else if n > before+5 {
			t.Errorf("round %d: %d goroutines, %d after the first", i, n, before)
		}
	}
	if prepared < 10 {
		t.Error("sockets not prepared:", prepared)
	}
	if err := c.Leave(); err != nil || c.Address() != "" {
		t.Fatal(err)
	}
}
