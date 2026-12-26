package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
)

// A sleeping computer hears one thing: a packet with its hardware address in it,
// sent inside its own home network. The hub is there, so it can send that.

const canWake = "wake"

// hardware lists the addresses of our network cards, for the hub.
func hardware() (out []string) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if usable(i) && len(i.HardwareAddr) == 6 && i.HardwareAddr[0]&2 == 0 { // not invented by software
			out = append(out, i.HardwareAddr.String())
		}
	}
	slices.Sort(out)
	return out[:min(len(out), 4)]
}

func cleanHardware(in []string) (out []string) {
	for _, s := range in[:min(len(in), 4)] {
		if m, err := net.ParseMAC(s); err == nil && len(m) == 6 {
			out = append(out, m.String())
		}
	}
	return
}

func magic(m net.HardwareAddr) []byte {
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(m, 16)...)
}

// broadcasts are the addresses that reach everybody in our own networks.
func broadcasts() (out []netip.AddrPort) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if !usable(i) || i.Flags&net.FlagBroadcast == 0 {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			p, err := netip.ParsePrefix(a.String())
			if err != nil || !p.Addr().Is4() || p.Bits() > 30 {
				continue
			}
			b := p.Addr().As4()
			for bit := p.Bits(); bit < 32; bit++ {
				b[bit/8] |= 0x80 >> (bit % 8)
			}
			out = append(out, netip.AddrPortFrom(netip.AddrFrom4(b), 9))
		}
	}
	return
}

func wake(cards []string) error {
	to := broadcasts()
	if len(to) == 0 {
		return errors.New("the hub is in no home network")
	}
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return err
	}
	defer c.Close()
	sent := 0
	for i := range 3 {
		if i > 0 {
			time.Sleep(200 * time.Millisecond)
		}
		for _, s := range cards {
			m, err := net.ParseMAC(s)
			if err != nil {
				continue
			}
			for _, a := range to {
				if _, e := c.WriteToUDPAddrPort(magic(m), a); e != nil {
					err = e
					detail("wake", "%s: %v", a, e)
				} else {
					sent++
				}
			}
		}
	}
	if sent == 0 {
		return errors.New("the hub could not send the signal")
	}
	return nil
}

// wakeDevice is called by a person at the hub or by a device.
func (h *hub) wakeDevice(name, who string) error {
	h.mu.Lock()
	var cards []string
	found, on := false, false
	for _, m := range h.members {
		if m.Name == name {
			found, on, cards = true, time.Since(m.seen) < onlineFor, slices.Clone(m.cards)
		}
	}
	h.mu.Unlock()
	switch {
	case !found:
		return fmt.Errorf("there is no device called %s", name)
	case on:
		return fmt.Errorf("%s is already on", name)
	case len(cards) == 0:
		return fmt.Errorf("%s has not told how to wake it. It must have been here once with a new version", name)
	}
	log.Printf("%s wakes %s", who, name)
	return wake(cards)
}

func (h *hub) serveWake(w http.ResponseWriter, r *http.Request) {
	id, ok := asker(r)
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 100))
	h.mu.Lock()
	m := h.members[id]
	may, who := m != nil && m.limit == nil, ""
	if m != nil {
		who = m.Name
	}
	h.mu.Unlock()
	if !ok || err != nil || !may {
		http.Error(w, "this device may not do that", http.StatusForbidden)
		return
	}
	if err := h.wakeDevice(strings.TrimSpace(string(b)), who); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
	}
}

func (d *daemon) wake(name string) error {
	d.mu.Lock()
	h, n := d.hub, d.node
	d.mu.Unlock()
	switch {
	case h != nil:
		return h.wakeDevice(name, "the hub")
	case n == nil:
		return errors.New("this device is not connected to a mesh")
	}
	n.mu.Lock()
	can := n.hubCan(canWake)
	n.mu.Unlock()
	if !can {
		return errors.New("the computer at home needs a newer version of sovmesh for this")
	}
	_, err := n.askHub("/wake", []byte(name))
	return plain(err)
}

// sleepsDeaf names a network card that is set not to listen while asleep.
func sleepsDeaf() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if !usable(i) || !strings.HasPrefix(i.Name, "e") { // only cables work well for this
			continue
		}
		if b, err := os.ReadFile("/sys/class/net/" + i.Name + "/device/power/wakeup"); err == nil && strings.TrimSpace(string(b)) == "disabled" {
			return i.Name
		}
	}
	return ""
}
