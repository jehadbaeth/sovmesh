package engine

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

// macOS chooses the name of the interface, utun and a number. Everywhere else we
// say mesh0.
var utun atomic.Pointer[net.Interface]

// run starts a program of the system.
func run(program string, args ...string) (string, error) {
	return runWith("", program, args...)
}

func runWith(input, program string, args ...string) (string, error) {
	c := exec.Command(program, args...)
	c.Stdin = strings.NewReader(input)
	out, err := c.CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%s %s: %w: %s", program, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), err
}

func openTun(_ string, id byte) (tun.Device, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("creating the network interface needs root")
	}
	t, err := tun.CreateTUN("utun", MTU)
	if err != nil {
		return nil, err
	}
	if err := configure(t, id); err != nil {
		t.Close()
		return nil, err
	}
	return &macTun{Device: t, me: MeshIP(id).As4()}, nil
}

func configure(t tun.Device, id byte) error {
	name, err := t.Name()
	if err != nil {
		return err
	}
	me := MeshIP(id).String()
	if _, err := run("/sbin/ifconfig", name, "inet", me, me, "netmask", "255.255.255.255", "mtu", fmt.Sprint(MTU), "up"); err != nil {
		return err
	}
	i, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}
	utun.Store(i)
	// Every address gets a route of its own. A Wi-Fi can hand out a route to
	// 10.77.0.1, which would win against ours for the whole network, and then
	// answer as the hub. The routes disappear with the interface.
	if err := changeRoute(unix.RTM_ADD, i, netip.PrefixFrom(MeshIP(0), 24)); err != nil {
		return err
	}
	for x := 1; x < 255; x++ {
		if byte(x) == id {
			continue
		}
		to := netip.PrefixFrom(MeshIP(byte(x)), 32)
		_ = changeRoute(unix.RTM_DELETE, nil, to) // from somebody else
		if err := changeRoute(unix.RTM_ADD, i, to); err != nil {
			return fmt.Errorf("the addresses of the mesh cannot be protected: %w", err)
		}
	}
	return nil
}

// changeRoute adds or deletes a route into the mesh.
func changeRoute(what int, i *net.Interface, to netip.Prefix) error {
	mask := net.CIDRMask(to.Bits(), 32)
	m := route.RouteMessage{Version: unix.RTM_VERSION, Type: what, Flags: unix.RTF_UP | unix.RTF_STATIC, ID: uintptr(os.Getpid()), Seq: 1,
		Addrs: make([]route.Addr, unix.RTAX_NETMASK+1)}
	m.Addrs[unix.RTAX_DST] = &route.Inet4Addr{IP: to.Masked().Addr().As4()}
	if to.Bits() == 32 {
		m.Flags |= unix.RTF_HOST
	} else {
		m.Addrs[unix.RTAX_NETMASK] = &route.Inet4Addr{IP: [4]byte(mask)}
	}
	if i != nil {
		m.Index = i.Index
		m.Addrs[unix.RTAX_GATEWAY] = &route.LinkAddr{Index: i.Index, Name: i.Name}
	}
	if err := sendRoute(&m); err != nil {
		return fmt.Errorf("route to %s: %w", to, err)
	}
	return nil
}

func sendRoute(m *route.RouteMessage) error {
	b, err := m.Marshal()
	if err != nil {
		return err
	}
	s, err := unix.Socket(unix.AF_ROUTE, unix.SOCK_RAW, unix.AF_INET)
	if err != nil {
		return err
	}
	defer unix.Close(s)
	if _, err := unix.Write(s, b); err != nil && !(m.Type == unix.RTM_ADD && errors.Is(err, unix.EEXIST)) {
		return err
	}
	return nil
}

// macTun makes room for the 4 bytes that macOS wants before each packet, and
// gives back what this computer sends to itself. The other systems do not put
// that into the interface.
type macTun struct {
	tun.Device
	me [4]byte
}

func (t *macTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	b := make([]byte, 4+65535)
	for {
		n, err := t.Device.Read([][]byte{b}, sizes, 4)
		if err != nil || n == 0 {
			return n, err
		}
		p := b[4 : 4+sizes[0]]
		if len(p) >= 20 && p[0]>>4 == 4 && bytes.Equal(p[12:16], t.me[:]) && bytes.Equal(p[16:20], t.me[:]) {
			_, _ = t.Device.Write([][]byte{b[:4+sizes[0]]}, 4)
			continue
		}
		copy(bufs[0][offset:], p)
		return 1, nil
	}
}

func (t *macTun) Write(bufs [][]byte, offset int) (int, error) {
	if offset >= 4 {
		return t.Device.Write(bufs, offset)
	}
	for i, p := range bufs {
		if _, err := t.Device.Write([][]byte{append(make([]byte, 4), p[offset:]...)}, 4); err != nil {
			return i, err
		}
	}
	return len(bufs), nil
}
