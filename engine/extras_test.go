package engine

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
)

func TestParseListening(t *testing.T) {
	const s = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0BC2 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1
   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 2
   2: 01004D0A:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 3
   3: 00000000:0051 0100007F:0000 01 00000000:00000000 00:00000000 00000000  1000        0 4
   4: 00000000000000000000000000000000:2000 00000000000000000000000000000000:0000 0A 0 0 0 0 0 5`
	if got := parseListening(s, MeshIP(1)); !slices.Equal(got, []uint16{3010, 80, 8192}) {
		t.Fatal(got)
	}
}

func TestParseNetstat(t *testing.T) {
	const windows = `
Aktive Verbindungen

  Proto  Lokale Adresse         Remoteadresse          Status
  TCP    0.0.0.0:135            0.0.0.0:0              ABHÖREN
  TCP    10.77.0.1:8096         0.0.0.0:0              ABHÖREN
  TCP    127.0.0.1:9000         0.0.0.0:0              ABHÖREN
  TCP    192.0.2.5:139          0.0.0.0:0              ABHÖREN
  TCP    10.77.0.1:50000        192.0.2.9:443          HERGESTELLT
  TCP    [::]:135               [::]:0                 ABHÖREN
  TCP    [::1]:7000             [::]:0                 ABHÖREN`
	const mac = `Active Internet connections (including servers)
Proto Recv-Q Send-Q  Local Address          Foreign Address        (state)
tcp4       0      0  *.8080                 *.*                    LISTEN
tcp46      0      0  *.3000                 *.*                    LISTEN
tcp4       0      0  127.0.0.1.631          *.*                    LISTEN
tcp4       0      0  10.77.0.1.80           *.*                    LISTEN
tcp4       0      0  10.77.0.1.50001        192.0.2.9.443          ESTABLISHED`
	if got := parseNetstat(windows, MeshIP(1)); !slices.Equal(got, []uint16{135, 8096}) {
		t.Error("Windows", got)
	}
	if got := parseNetstat(windows, netip.MustParseAddr("255.255.255.255")); !slices.Equal(got, []uint16{135}) {
		t.Error("on all addresses", got)
	}
	if got := parseNetstat(mac, MeshIP(1)); !slices.Equal(got, []uint16{80, 3000, 8080}) {
		t.Error("macOS", got)
	}
}

// Some systems do not let a computer reach its own mesh address.
func TestPageOverTheLocalAddress(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<title>Shelf</title>"))
	}))
	defer s.Close()
	port := netip.MustParseAddrPort(s.Listener.Addr().String()).Port()
	me := netip.MustParseAddr("127.99.99.99") // nothing listens there
	if got, _ := findServices(t.Context(), me, []uint16{port}, []uint16{port}, nil); len(got) != 1 || got[0].Name != "Shelf" {
		t.Error("not found", got)
	}
	if got, _ := findServices(t.Context(), me, []uint16{port}, nil, nil); len(got) != 0 {
		t.Error("a page only for this computer was found", got)
	}
}

func TestAMovingTitleBecomesQuiet(t *testing.T) {
	p, now := newPages(), time.Now()
	name := func(s string) string {
		l := []Service{{Port: 80, Name: s}}
		p.steady(l, now)
		now = now.Add(time.Minute)
		return l[0].Name
	}
	var got []string
	for _, s := range []string{"Starting", "Mail", "Mail (1)", "Mail (2)", "Mail (3)", "Mail (4)"} {
		got = append(got, name(s))
	}
	if !slices.Equal(got, []string{"Starting", "Mail", "Mail (1)", "Mail (2)", "Mail (2)", "Mail (2)"}) {
		t.Fatal(got)
	}
	if now = now.Add(time.Hour); name("Other") != "Other" {
		t.Fatal("it never changes again")
	}
}

// The hub believes a computer only what it has seen itself, and nobody hears of
// a page that is not for them.
func TestPagesOfOtherComputers(t *testing.T) {
	s, err := newStation(HubID, newPrivateKey(), System{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.stop)
	h := newHub(s)
	h.addrs = func() []netip.AddrPort { return nil }
	key := func(b byte) string { return publicKey(bytes.Repeat([]byte{b}, 32)) }
	for id := byte(2); id < 6; id++ {
		h.members[id] = &member{peerInfo: peerInfo{ID: id, Name: "d", Key: key(id)}, abilities: abilities}
	}
	h.members[4].limit = &limit{To: []grant{{ID: 2, Ports: []portRange{{80, 80}}}}}
	list := []Service{{Port: 80, Name: "Pi\x1b[31m", Address: "192.0.2.1"}, {Port: 81, Name: "shut"}, {Port: 82, Name: "for me"}, {Port: 82, Name: "twice"}, {Port: 83, Icon: "../x", Name: "new"}}
	r, err := h.sync(2, syncRequest{Can: abilities, PagesTag: "one", Pages: &list})
	if err != nil || r.PagesTag != "one" || len(r.Shut) != 0 {
		t.Fatal(r, err)
	}
	seen := func(id byte) (out []string) {
		r, err := h.sync(id, syncRequest{Can: abilities})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range r.Peers {
			for _, s := range p.Services {
				out = append(out, s.Name+s.Address)
			}
		}
		return
	}
	if got := seen(3); len(got) != 0 {
		t.Fatal("told before anybody has looked", got)
	}
	now := time.Now()
	m := &h.members[2].told
	m.tried, m.open = map[uint16]time.Time{80: now, 81: now, 82: now}, map[uint16]bool{80: true, 82: true}
	if got := seen(3); !slices.Equal(got, []string{"Pi[31m", "for me"}) {
		t.Fatalf("%q", got)
	}
	if got := seen(4); !slices.Equal(got, []string{"Pi[31m"}) {
		t.Fatalf("a guest sees %q", got)
	}
	if r, _ := h.sync(2, syncRequest{Can: abilities}); !slices.Equal(r.Shut, []uint16{81}) {
		t.Fatal("not told what is shut", r.Shut)
	}
	if h.sync(2, syncRequest{Can: abilities, PagesTag: "two", Pages: &[]Service{}}); len(seen(3)) == 0 {
		t.Fatal("a list may not change each second")
	}
	m.at = time.Time{}
	if h.sync(2, syncRequest{Can: abilities, PagesTag: "two", Pages: &[]Service{}}); len(seen(3)) != 0 || len(m.open) != 0 {
		t.Fatal("still there")
	}
	// Those of a guest are not shown to anybody.
	_, _ = h.sync(4, syncRequest{Can: abilities, PagesTag: "x", Pages: &list})
	h.members[4].told.tried, h.members[4].told.open = map[uint16]time.Time{80: now}, map[uint16]bool{80: true}
	if got := seen(3); len(got) != 0 {
		t.Fatal("a page of a guest", got)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range [][2]string{{"0.10.0", "0.9.2"}, {"1.0.0", "0.99.99"}, {"0.8.1", "0.8.0"}} {
		if !newer(c[0], c[1]) || newer(c[1], c[0]) {
			t.Error(c)
		}
	}
	if newer("0.8.0", "0.8.0") || newer("", "0.8.0") || newer("9.x.1", "0.8.0") {
		t.Error("not newer")
	}
}

func TestMagic(t *testing.T) {
	m, _ := net.ParseMAC("02:00:5e:10:00:01")
	p := magic(m)
	if len(p) != 102 || !bytes.Equal(p[:6], bytes.Repeat([]byte{255}, 6)) || !bytes.Equal(p[96:], m) {
		t.Fatal(p)
	}
	if got := cleanHardware([]string{"02:00:5E:10:00:01", "rubbish", "02:00:00:00:fe:80:00:00"}); !slices.Equal(got, []string{"02:00:5e:10:00:01"}) {
		t.Fatal(got)
	}
}

func TestServicesOnlyWhatIsAllowed(t *testing.T) {
	h := &hub{pages: &pages{found: []Service{{Port: 80, Name: "a"}, {Port: 8096, Name: "b"}}}}
	if got := h.servicesFor(&limit{To: []grant{{ID: HubID, Ports: []portRange{{8000, 9000}}}}}); len(got) != 1 || got[0].Name != "b" {
		t.Fatal(got)
	}
	if len(h.servicesFor(&limit{})) != 0 || len(h.servicesFor(nil)) != 2 {
		t.Fatal("wrong pages")
	}
}

func TestReportHidesNames(t *testing.T) {
	d := newDaemon(t)
	all := []DeviceStatus{{Name: "anna", Address: "10.77.0.4", About: About{Host: "Anna's Phone"}}, {Name: "tv", Address: "10.77.0.5"}}
	got := d.hideNames(maskAll("anna (Anna's Phone) and tv, tv at "+netip.MustParseAddr("198.51.100.7").String()+" 02:00:5e:10:00:01, savanna stays"), all, Status{Name: "me", Me: About{Host: "desk"}})
	want := "device-4 (host-4) and device-5, device-5 at 198.51.x.x xx:xx:xx:xx:xx:xx, savanna stays"
	if got != want {
		t.Fatal(got)
	}
	if strings.Contains(d.report(), "198.51.100") {
		t.Fatal("an address")
	}
}

func TestCheckWithoutIPv4(t *testing.T) {
	old := hasV4
	t.Cleanup(func() { hasV4 = old })
	tun, _, err := builtInStack(MeshIP(2))
	if err != nil {
		t.Fatal(err)
	}
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	t.Cleanup(dev.Close)
	n := &node{station: &station{dev: dev}, reflector: netip.MustParseAddrPort("[2001:db8::1]:1")}
	titles := func(v4 bool, locals ...string) (s string) {
		hasV4 = func() bool { return v4 }
		n.locals = func() (out []netip.AddrPort) {
			for _, l := range locals {
				out = append(out, netip.MustParseAddrPort(l))
			}
			return
		}
		n.checkNode(func(level, title, _, _ string) { s += level + " " + title + "\n" })
		return
	}
	const none, strict = "bad This network gave your device no IPv4 address", "IPv4 is blocked or very strict"
	if s := titles(false, "[2001:db8::2]:1"); !strings.Contains(s, none) || strings.Contains(s, strict) {
		t.Error(s)
	}
	// Mobile data: no address of its own, but the provider translates.
	if s := titles(true, "[2001:db8::2]:1"); strings.Contains(s, none) || !strings.Contains(s, strict) {
		t.Error(s)
	}
	if s := titles(false); strings.Contains(s, none) { // no network at all
		t.Error(s)
	}
}

// The real question to the system. In a namespace with only IPv6 the answer has to be no.
func TestHasV4(t *testing.T) {
	want, ok := os.LookupEnv("WANT_V4")
	if !ok {
		t.Skip("run by test/v4test.sh")
	}
	if got := hasV4(); got != (want == "yes") {
		t.Fatal(got)
	}
}

// Races that have worked, and a phone that sleeps, are no reason to blame a firewall.
func TestCheckCountsOnlyFailures(t *testing.T) {
	tun, _, err := builtInStack(MeshIP(2))
	if err != nil {
		t.Fatal(err)
	}
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	t.Cleanup(dev.Close)
	p := &peerPath{info: peerInfo{ID: 3, Name: "phone", Online: true}, raceNr: 13}
	n := &node{station: &station{dev: dev, route: &router{}}, peers: map[byte]*peerPath{3: p}, locals: func() []netip.AddrPort { return nil }}
	check := func() (s string) {
		n.checkNode(func(_, title, text, _ string) { s += title + ". " + text + "\n" })
		return
	}
	if s := check(); strings.Contains(s, "have failed") {
		t.Error(s)
	}
	p.failed = 2
	if s := check(); !strings.Contains(s, "2 tries for a direct connection have failed") {
		t.Error(s)
	}
	p.info.Rest = true
	if s := check(); strings.Contains(s, "have failed") || !strings.Contains(s, "phone is resting") {
		t.Error(s)
	}
}
