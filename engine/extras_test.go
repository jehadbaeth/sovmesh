package engine

import (
	"bytes"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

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
	h := &hub{services: []Service{{Port: 80, Name: "a"}, {Port: 8096, Name: "b"}}}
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
