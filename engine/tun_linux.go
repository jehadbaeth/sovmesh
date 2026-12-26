package engine

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"

	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/tun"
)

// openTun creates the interface, which needs CAP_NET_ADMIN and nothing else. The
// interface disappears when the program ends.
//
// Without that right it uses an interface that root has created for this user:
//
//	ip tuntap add dev mesh0 mode tun user NAME
//	ip addr add 10.77.0.ID/24 dev mesh0
//	ip link set mesh0 mtu 1280 up
func openTun(name string, id byte) (tun.Device, error) {
	i, err := net.InterfaceByName(name)
	if err != nil {
		return createTun(name, id)
	}
	want := netip.PrefixFrom(MeshIP(id), 24).String()
	as, err := i.Addrs()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(as, func(a net.Addr) bool { return a.String() == want }) {
		return nil, fmt.Errorf("interface %s needs the address %s", name, want)
	}
	if i.MTU > MTU || i.Flags&net.FlagUp == 0 {
		return nil, fmt.Errorf("interface %s must be up with an MTU of %d or less, it has %d", name, MTU, i.MTU)
	}
	fd, err := attachTun(name)
	if err != nil {
		return nil, err
	}
	t, _, err := tun.CreateUnmonitoredTUNFromFD(fd)
	return t, err
}

// TunFromFD uses an interface that is already open, such as the one of an
// Android VPN service.
func TunFromFD(fd int) (tun.Device, error) {
	t, _, err := tun.CreateUnmonitoredTUNFromFD(fd)
	if err != nil {
		unix.Close(fd)
	}
	return t, err
}

func attachTun(name string) (int, error) {
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	r, err := unix.NewIfreq(name)
	if err == nil {
		r.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)
		err = unix.IoctlIfreq(fd, unix.TUNSETIFF, r)
	}
	if err != nil {
		unix.Close(fd)
		if errors.Is(err, unix.EPERM) {
			return -1, fmt.Errorf("no right to create or use the interface %s, the program needs CAP_NET_ADMIN: %w", name, err)
		}
		return -1, fmt.Errorf("cannot use interface %s: %w", name, err)
	}
	return fd, nil
}

func createTun(name string, id byte) (tun.Device, error) {
	fd, err := attachTun(name)
	if err != nil {
		return nil, err
	}
	if err := configure(name, id); err != nil {
		unix.Close(fd) // removes the interface
		return nil, fmt.Errorf("setting up interface %s: %w", name, err)
	}
	err = useBBR(name, id)
	if err != nil {
		log.Printf("uploads over mobile data will be slower: BBR is not available (%v)", err)
	}
	if err := holdMesh(name, id, err == nil); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("the addresses of the mesh cannot be protected: %w", err)
	}
	t, _, err := tun.CreateUnmonitoredTUNFromFD(fd)
	return t, err
}

func configure(name string, id byte) error {
	s, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(s)
	ip := MeshIP(id).As4()
	for _, c := range []struct {
		what uint
		set  func(*unix.Ifreq) error
	}{
		{unix.SIOCSIFADDR, func(r *unix.Ifreq) error { return r.SetInet4Addr(ip[:]) }},
		{unix.SIOCSIFNETMASK, func(r *unix.Ifreq) error { return r.SetInet4Addr([]byte{255, 255, 255, 0}) }},
		{unix.SIOCSIFMTU, func(r *unix.Ifreq) error { r.SetUint32(MTU); return nil }},
		{unix.SIOCSIFFLAGS, func(r *unix.Ifreq) error { r.SetUint16(unix.IFF_UP); return nil }},
	} {
		r, err := unix.NewIfreq(name)
		if err != nil {
			return err
		}
		if err := c.set(r); err != nil {
			return err
		}
		if err := unix.IoctlIfreq(s, c.what, r); err != nil {
			return err
		}
	}
	return nil
}
