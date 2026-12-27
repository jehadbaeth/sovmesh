package engine

import (
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCode(t *testing.T) {
	c := code{id: 7, addrs: []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:41900"), netip.MustParseAddrPort("[2001:db8::1]:41900")}}
	c.hubKey[3], c.secret[5] = 9, 8
	s := c.String()
	got, err := parseCode("  " + s[:40] + "\n" + s[40:] + " ")
	if err != nil || got.id != 7 || got.hubKey != c.hubKey || got.secret != c.secret || len(got.addrs) != 2 || got.addrs[1] != c.addrs[1] {
		t.Fatal(got, err)
	}
	for i := len(codePrefix); i < len(s)-1; i++ {
		x := byte('A')
		if s[i] == x {
			x = 'B'
		}
		if _, err := parseCode(s[:i] + string(x) + s[i+1:]); err == nil {
			t.Fatal("accepted a wrong letter at", i)
		}
		if _, err := parseCode(s[:i]); err == nil {
			t.Fatal("accepted a short code")
		}
	}
}

func newDaemon(t *testing.T) *daemon { return &daemon{dir: t.TempDir(), quit: func() {}} }

func TestPairing(t *testing.T) {
	t.Parallel()
	hd, a := newDaemon(t), newDaemon(t)
	if err := hd.becomeHub(InitRequest{Port: 0}); err == nil {
		t.Fatal("accepted port 0")
	}
	if err := hd.becomeHub(InitRequest{Port: freePort()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hd.hub.st.stop)
	port := uint16(hd.conf.Port)
	hd.hub.mu.Lock()
	hd.hub.addrs = func() []netip.AddrPort { return loopback(port) }
	hd.hub.mu.Unlock()
	if err := hd.becomeHub(InitRequest{Port: freePort()}); err == nil {
		t.Fatal("two roles")
	}
	for _, n := range []string{"", "A", "a b", "../x", "-a", strings.Repeat("a", 40)} {
		if _, err := hd.add(n); err == nil {
			t.Errorf("accepted the name %q", n)
		}
	}
	c, err := hd.add("laptop")
	if err != nil {
		t.Fatal(err)
	}
	lost := c // asked again before it was used: only the new code counts
	if c, err = hd.add("laptop"); err != nil || len(hd.devices()) != 1 {
		t.Fatal("no new code:", err)
	}
	if err := a.join(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.node.stop)
	if _, err := hd.add("laptop"); err == nil {
		t.Fatal("same name twice")
	}
	replaced := make(chan error, 1) // takes a while, so next to the rest
	other := newDaemon(t)
	go func() { replaced <- other.join(lost) }()
	waitFor(t, "device online", 15*time.Second, func() bool { return hd.status().Devices[0].State == "online" && a.status().HubOK })
	key, _ := os.ReadFile(a.file("key"))
	conf, _ := os.ReadFile(hd.file("hub.json"))
	if len(key) == 0 || strings.Contains(string(conf), strings.TrimSpace(string(key))) {
		t.Error("the hub knows the private key")
	}
	used := newDaemon(t)
	if err := used.join(c); err == nil {
		t.Error("the code worked twice")
	}
	if err := <-replaced; err == nil {
		t.Error("the replaced code works")
	}

	old, err := hd.add("late")
	if err != nil {
		t.Fatal(err)
	}
	late, _ := parseCode(old)
	hd.hub.mu.Lock()
	hd.hub.pending[late.id].Until = time.Now().Add(-time.Second)
	hd.hub.mu.Unlock()
	if err := used.join(old); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Error("old code:", err)
	}
	if err := hd.remove("laptop"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "device cut off", 20*time.Second, func() bool { return !a.status().HubOK })
	if n, err := hd.add("next"); err != nil {
		t.Error(err)
	} else if p, _ := parseCode(n); p.id != late.id+1 {
		t.Error("number given out again:", p.id)
	}
}
