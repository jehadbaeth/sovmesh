package engine

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestNameTable(t *testing.T) {
	n := nameTable([]named{{1, "homelab", "Latitude"}, {2, "pc", "Desktop"}, {3, "phone", "Anna's Phone"}, {4, "tablet", "Desktop"}, {5, "tv", "phone"}, {6, "bad name", "x y"}})
	for name, id := range map[string]byte{"hub": 1, "homelab": 1, "latitude": 1, "pc": 2, "phone": 3, "annas-phone": 3, "tablet": 4, "tv": 5, "x-y": 6} {
		if n[name] != id {
			t.Errorf("%s is %d, want %d", name, n[name], id)
		}
	}
	if _, ok := n["desktop"]; ok || len(n) != 9 {
		t.Error("a name that two devices use must not lead to either:", n)
	}
	for in, want := range map[string]string{"--": "", "Ünï": "n", strings.Repeat("a", 40): strings.Repeat("a", 31), "a  b!": "a-b"} {
		if got := hostLabel(in); got != want {
			t.Errorf("%q gives %q", in, got)
		}
	}
}

func TestApplyHosts(t *testing.T) {
	d := t.TempDir()
	from, hosts := filepath.Join(d, "names"), filepath.Join(d, "hosts")
	put := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	is := func(want string) {
		t.Helper()
		if b, _ := os.ReadFile(hosts); string(b) != want {
			t.Fatalf("got %q, want %q", b, want)
		}
	}
	own := "127.0.0.1 localhost\n192.0.2.7 printer" // no newline at the end
	put(hosts, own)
	put(from, hostsText(map[string]byte{"hub": 1, "homelab": 1, "pc": 2}))
	block := func(s string) string { return hostsBegin + "\n" + s + hostsEnd + "\n" }
	for range 2 {
		if err := ApplyHosts(from, hosts); err != nil {
			t.Fatal(err)
		}
		is(own + "\n" + block("10.77.0.1 homelab.mesh hub.mesh\n10.77.0.2 pc.mesh\n"))
	}
	put(from, hostsText(map[string]byte{"hub": 1}))
	b, _ := os.ReadFile(hosts)
	put(hosts, string(b)+"192.0.2.8 later\n")
	if err := ApplyHosts(from, hosts); err != nil {
		t.Fatal(err)
	}
	is(own + "\n192.0.2.8 later\n" + block("10.77.0.1 hub.mesh\n"))
	before, _ := os.ReadFile(hosts)
	for _, bad := range []string{"10.77.0.1 bank.example\n", "192.0.2.1 pc.mesh\n", "10.77.0.1 a.mesh\n\n", "10.77.0.999 a.mesh\n", "10.77.0.1 a.mesh # x\n"} {
		put(from, bad)
		if ApplyHosts(from, hosts) == nil {
			t.Errorf("accepted %q", bad)
		}
		is(string(before))
	}
	if err := ApplyHosts("", hosts); err != nil {
		t.Fatal(err)
	}
	is(own + "\n192.0.2.8 later\n")
	_ = os.Remove(from)
	_ = os.Symlink(hosts, from)
	if ApplyHosts(from, hosts) == nil {
		t.Error("followed a link")
	}
}

// upstream is a name server that knows one address for everything. Over UDP it
// says that names beginning with "big" need TCP.
func upstream(t *testing.T) netip.AddrPort {
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", u.LocalAddr().String())
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { u.Close(); l.Close() })
	do := func(q []byte, tcp bool) []byte {
		var p dnsmessage.Parser
		h, _ := p.Start(q)
		ask, _ := p.Question()
		if !tcp && strings.HasPrefix(ask.Name.String(), "big") {
			return cut(q)
		}
		if ask.Type != dnsmessage.TypeA {
			return reply(h, &ask, dnsmessage.RCodeSuccess, nil)
		}
		return reply(h, &ask, dnsmessage.RCodeSuccess, &[4]byte{192, 0, 2, 9})
	}
	go func() {
		b := make([]byte, 2000)
		for {
			n, from, err := u.ReadFrom(b)
			if err != nil {
				return
			}
			_, _ = u.WriteTo(do(b[:n], false), from)
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if q, err := readTCP(c); err == nil {
				_ = writeTCP(c, do(q, true))
			}
			c.Close()
		}
	}()
	return u.LocalAddr().(*net.UDPAddr).AddrPort()
}

func TestNameServer(t *testing.T) {
	good := upstream(t)
	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	servers := []netip.AddrPort{silent.LocalAddr().(*net.UDPAddr).AddrPort(), good}
	var prepared atomic.Int32
	k, _ := newKey(t)
	// The whole way: an app's stack, our router, the name server and back.
	s, err := newStation(3, k, System{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	d, err := newNameServer(func() map[string]byte { return map[string]byte{"homelab": 1} },
		System{DNS: func() []netip.AddrPort { return servers }, Prepare: func(uintptr) error { prepared.Add(1); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	s.route.dns.Store(d)
	go s.route.toPhone(d.tun)
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return s.net.DialContext(ctx, network, netip.AddrPortFrom(NameServer, 53).String())
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for name, want := range map[string]string{"homelab.mesh.": "10.77.0.1", "HomeLab.MESH.": "10.77.0.1", "example.com.": "192.0.2.9", "big.example.com.": "192.0.2.9"} {
		start := time.Now()
		if got, err := r.LookupHost(ctx, name); err != nil || len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v %v", name, got, err)
		}
		t.Log(name, time.Since(start).Round(time.Millisecond))
	}
	_, err = r.LookupHost(ctx, "nobody.mesh.")
	if e, ok := err.(*net.DNSError); !ok || !e.IsNotFound {
		t.Error("unknown name:", err)
	}
	if prepared.Load() == 0 {
		t.Error("sockets not kept out of the VPN")
	}
	if g := d.good.Load(); g == nil || *g != good {
		t.Error("does not remember the server that works")
	}
	servers = nil
	if a := d.answer(must(question("example.com.")), false); a == nil || a[3]&15 != byte(dnsmessage.RCodeServerFailure) {
		t.Error("no clear failure without servers")
	}
	for _, junk := range [][]byte{nil, {1}, make([]byte, 12), make([]byte, 600)} {
		d.answer(junk, false)
		cut(junk)
	}
}

func question(name string) ([]byte, error) {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 7, RecursionDesired: true})
	_ = b.StartQuestions()
	_ = b.Question(dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET})
	return b.Finish()
}

func TestHostsFromFirstName(t *testing.T) {
	dir := t.TempDir()
	hosts, from := filepath.Join(dir, "hosts"), filepath.Join(dir, "names")
	old := "127.0.0.1 localhost\n# homemesh begin, written by the program\n10.77.0.1 hub.mesh\n# homemesh end\n192.0.2.1 other\n"
	if err := errors.Join(os.WriteFile(hosts, []byte(old), 0o644), os.WriteFile(from, []byte("10.77.0.2 pc.mesh\n"), 0o644), ApplyHosts(from, hosts)); err != nil {
		t.Fatal(err)
	}
	want := "127.0.0.1 localhost\n192.0.2.1 other\n" + hostsBegin + "\n10.77.0.2 pc.mesh\n" + hostsEnd + "\n"
	if got := string(must(os.ReadFile(hosts))); got != want {
		t.Errorf("got %q", got)
	}
}
