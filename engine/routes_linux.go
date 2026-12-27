package engine

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Our own packets to the hub must not go into the mesh again. They carry a mark,
// and the first rule sends them the usual way. The others are for the rest:
//
//	home networks             table 28005, before all others
//	DNS questions             table 28006, or the hotel would see them
//	private addresses         table main without its default route, so that the
//	                          network here stays usable. Not other addresses, or
//	                          a Wi-Fi could hand out routes that lead past home
//	the rest                  table 28006, which leads into the mesh
//	DNS once more             table main, for systemd-resolved, which insists on a
//	                          network card and would fail otherwise. THIS LEAKS
//	                          names, see docs/SECURITY.md
//	what is left              refused, also after a crash
//
// The routes disappear with the interface, also after a crash. The rules stay
// then, until the program starts again.
const (
	ourMark   = 0x6d657368
	tableMesh = 28004
	tableHome = 28005
	tableAll  = 28006
	rulePrio  = 5270
)

// nearby are addresses that never lead to the internet.
var nearby = map[byte][]string{
	unix.AF_INET:  {"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4"},
	unix.AF_INET6: {"fe80::/10", "fc00::/7", "ff00::/8"},
}

func stillBlocked() bool { return blocked() }

func markSocket(fd uintptr) error {
	_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK, ourMark) // without the right we set no routes either
	return nil
}

func nlAttr(kind uint16, v []byte) []byte {
	b := binary.NativeEndian.AppendUint16(nil, uint16(4+len(v)))
	b = append(binary.NativeEndian.AppendUint16(b, kind), v...)
	return append(b, make([]byte, (4-len(b)%4)%4)...)
}

func nl32(kind uint16, v uint32) []byte {
	return nlAttr(kind, binary.NativeEndian.AppendUint32(nil, v))
}

func netlink(kind, flags uint16, m []byte) error {
	h := binary.NativeEndian.AppendUint32(nil, uint32(16+len(m)))
	h = binary.NativeEndian.AppendUint16(h, kind)
	h = binary.NativeEndian.AppendUint16(h, unix.NLM_F_REQUEST|unix.NLM_F_ACK|flags)
	h = append(h, 1, 0, 0, 0, 0, 0, 0, 0)
	s, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(s)
	if err := unix.Sendto(s, append(h, m...), 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	b := make([]byte, 8192)
	n, _, err := unix.Recvfrom(s, b, 0)
	if err != nil {
		return err
	}
	if n < 20 || binary.NativeEndian.Uint16(b[4:]) != unix.NLMSG_ERROR {
		return unix.EPROTO
	}
	if e := int32(binary.NativeEndian.Uint32(b[16:])); e != 0 {
		return unix.Errno(-e)
	}
	return nil
}

func route(kind, flags uint16, family byte, table int, to netip.Prefix, iface int, src netip.Addr) error {
	m := []byte{family, byte(max(0, to.Bits())), 0, 0, unix.RT_TABLE_UNSPEC, unix.RTPROT_STATIC, unix.RT_SCOPE_LINK, unix.RTN_UNICAST, 0, 0, 0, 0}
	m = append(m, nl32(unix.RTA_TABLE, uint32(table))...)
	if to.Bits() > 0 {
		m = append(m, nlAttr(unix.RTA_DST, to.Masked().Addr().AsSlice())...)
	}
	if src.IsValid() {
		m = append(m, nlAttr(unix.RTA_PREFSRC, src.AsSlice())...)
	}
	m = append(m, nl32(unix.RTA_OIF, uint32(iface))...)
	return netlink(kind, flags, m)
}

const (
	fraFwmark, fraSuppress, fraTable, fraFwmask, fraPriority = 10, 14, 15, 16, 6
	fraIPProto, fraDport                                     = 22, 24
)

// holdMesh makes sure that packets for the mesh go into the mesh or nowhere. A
// Wi-Fi can hand out a route to 10.77.0.1, which would win against ours in the
// table main, and then answer as the hub.
//
// After a crash the rules stay, because a browser would go on asking for a page
// of the hub. A normal stop removes them, see RunDaemon: an older version does
// not know them and could not be reached.
func holdMesh(name string, id byte, bbr bool) error {
	if err := meshRoute(name, id, tableMesh, bbr); err != nil {
		return err
	}
	releaseHold()
	all := netip.PrefixFrom(MeshIP(0), 24)
	for _, r := range []sysRule{{prio: rulePrio - 2, to: all, table: tableMesh}, {prio: rulePrio - 1, to: all, stop: true}} {
		if err := addRule(unix.AF_INET, r); err != nil {
			return err
		}
	}
	return nil
}

// ReleaseMesh removes everything that would stay after the end of the program.
func ReleaseMesh() {
	releaseHold()
	clearRules()
	if err := unblock(); err != nil {
		detail("routes", "removing the block: %v", err)
	}
}

func releaseHold() {
	for prio := rulePrio - 2; prio < rulePrio; prio++ {
		for range 10 {
			if delRule(unix.AF_INET, prio) != nil {
				break
			}
		}
	}
}

type sysRule struct {
	to          netip.Prefix // only for packets to these addresses
	prio, table int
	ours        bool // only for our own packets
	stop        bool // no route instead of a table
	noDefault   bool // take a route from the table only if it is not the default
	proto       byte
	port        uint16
}

func addRule(family byte, r sysRule) error {
	action := byte(1) // look into the table
	if r.stop {
		action = 7 // unreachable
	}
	m := []byte{family, 0, 0, 0, unix.RT_TABLE_UNSPEC, 0, 0, action, 0, 0, 0, 0}
	if r.to.IsValid() {
		m[1] = byte(r.to.Bits())
		m = append(m, nlAttr(1, r.to.Addr().AsSlice())...)
	}
	m = append(m, nl32(fraPriority, uint32(r.prio))...)
	if !r.stop {
		m = append(m, nl32(fraTable, uint32(r.table))...)
	}
	if r.ours {
		m = append(m, nl32(fraFwmark, ourMark)...)
		m = append(m, nl32(fraFwmask, 0xffffffff)...)
	}
	if r.noDefault {
		m = append(m, nl32(fraSuppress, 0)...)
	}
	if r.proto != 0 {
		m = append(m, nlAttr(fraIPProto, []byte{r.proto})...)
		p := binary.NativeEndian.AppendUint16(nil, r.port)
		m = append(m, nlAttr(fraDport, append(p, p...))...)
	}
	return netlink(unix.RTM_NEWRULE, unix.NLM_F_CREATE|unix.NLM_F_EXCL, m)
}

func clearRules() {
	for _, family := range []byte{unix.AF_INET, unix.AF_INET6} {
		for prio := rulePrio; prio < rulePrio+9; prio++ {
			for range 10 { // there may be leftovers of a crash
				if delRule(family, prio) != nil {
					break
				}
			}
		}
	}
}

func delRule(family byte, prio int) error {
	m := []byte{family, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	return netlink(unix.RTM_DELRULE, 0, append(m, nl32(fraPriority, uint32(prio))...))
}

// strictFilter tells whether the kernel drops packets that arrive on another
// interface than answers to them would take. It would drop those of the hub.
func strictFilter() bool {
	ifs, _ := net.Interfaces()
	read := func(name string) string {
		b, _ := os.ReadFile("/proc/sys/net/ipv4/conf/" + name + "/rp_filter")
		return strings.TrimSpace(string(b))
	}
	all := read("all") // the higher one of the two counts
	for _, i := range ifs {
		if own := read(i.Name); usable(i) && max(own, all) == "1" {
			return true
		}
	}
	return false
}

// routesFor returns the function that sets the routes of this system.
func routesFor(name string) func(Routes) error {
	set := setRoutes(name)
	return func(r Routes) error {
		// First the block, so that nothing leaves while the rules change.
		var err error
		if r.Internet {
			err = block(name, r.names)
		}
		err = errors.Join(err, set(r))
		if !r.Internet {
			err = errors.Join(err, unblock())
		}
		if err != nil && r.Internet { // going past home would be worse than no internet
			closeOff()
		}
		return err
	}
}

type famRule struct {
	family byte
	sysRule
}

// closeOff leaves only our own packets and the network here.
func closeOff() {
	clearRules()
	for _, f := range []byte{unix.AF_INET, unix.AF_INET6} {
		rules := []sysRule{{prio: rulePrio, ours: true, table: unix.RT_TABLE_MAIN}, {prio: rulePrio + 8, stop: true}}
		for _, p := range nearby[f] {
			rules = append(rules, sysRule{prio: rulePrio + 5, to: netip.MustParsePrefix(p), table: unix.RT_TABLE_MAIN, noDefault: true})
		}
		for _, r := range rules {
			if err := addRule(f, r); err != nil && !errors.Is(err, unix.EAFNOSUPPORT) {
				detail("routes", "closing: %v", err)
			}
		}
	}
}

func setRoutes(name string) func(Routes) error {
	return func(r Routes) error {
		clearRules()
		i, err := net.InterfaceByName(name)
		if err != nil {
			if !r.Internet && len(r.Home) == 0 {
				return nil
			}
			return err
		}
		everything := netip.PrefixFrom(netip.IPv4Unspecified(), 0)
		// Old routes. An error means that there were none.
		_ = route(unix.RTM_DELROUTE, 0, unix.AF_INET, tableAll, everything, i.Index, netip.Addr{})
		for range 32 {
			if route(unix.RTM_DELROUTE, 0, unix.AF_INET, tableHome, everything, i.Index, netip.Addr{}) != nil {
				break
			}
		}
		if !r.Internet && len(r.Home) == 0 {
			return nil
		}
		if r.Internet && strictFilter() {
			return errors.New("this system drops packets that take another way back (rp_filter is 1). Set net.ipv4.conf.all.rp_filter to 2")
		}
		var src netip.Addr
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
				src = p.Addr()
			}
		}
		add := func(err error, what string) error {
			if err != nil && !errors.Is(err, unix.EEXIST) {
				return fmt.Errorf("%s: %w", what, err)
			}
			return nil
		}
		const make4 = unix.NLM_F_CREATE | unix.NLM_F_REPLACE
		for _, p := range r.Home {
			if err := add(route(unix.RTM_NEWROUTE, make4, unix.AF_INET, tableHome, p, i.Index, src), "route to "+p.String()); err != nil {
				return err
			}
		}
		rules := []famRule{
			{unix.AF_INET, sysRule{prio: rulePrio, ours: true, table: unix.RT_TABLE_MAIN}},
			{unix.AF_INET, sysRule{prio: rulePrio + 1, ours: true, stop: true}},
		}
		if len(r.Home) > 0 {
			rules = append(rules, famRule{unix.AF_INET, sysRule{prio: rulePrio + 2, table: tableHome}})
		}
		if r.Internet {
			if err := add(route(unix.RTM_NEWROUTE, make4, unix.AF_INET, tableAll, everything, i.Index, src), "default route"); err != nil {
				return err
			}
			// Our program answers these packets with "no route", see reject.go.
			if err := route(unix.RTM_NEWROUTE, make4, unix.AF_INET6, tableAll, netip.PrefixFrom(netip.IPv6Unspecified(), 0), i.Index, netip.Addr{}); err != nil && !errors.Is(err, unix.EAFNOSUPPORT) && !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EINVAL) {
				return fmt.Errorf("IPv6 cannot be stopped: %w", err)
			}
			rules = append(rules,
				famRule{unix.AF_INET6, sysRule{prio: rulePrio, ours: true, table: unix.RT_TABLE_MAIN}},
				famRule{unix.AF_INET6, sysRule{prio: rulePrio + 1, ours: true, stop: true}})
			for _, f := range []byte{unix.AF_INET, unix.AF_INET6} {
				for _, p := range nearby[f] {
					rules = append(rules, famRule{f, sysRule{prio: rulePrio + 5, to: netip.MustParsePrefix(p), table: unix.RT_TABLE_MAIN, noDefault: true}})
				}
				rules = append(rules,
					famRule{f, sysRule{prio: rulePrio + 3, table: tableAll, proto: 17, port: 53}},
					famRule{f, sysRule{prio: rulePrio + 4, table: tableAll, proto: 6, port: 53}},
					famRule{f, sysRule{prio: rulePrio + 6, table: tableAll}},
					famRule{f, sysRule{prio: rulePrio + 7, table: unix.RT_TABLE_MAIN, proto: 17, port: 53}},
					famRule{f, sysRule{prio: rulePrio + 7, table: unix.RT_TABLE_MAIN, proto: 6, port: 53}},
					famRule{f, sysRule{prio: rulePrio + 8, stop: true}})
			}
		}
		for _, x := range rules {
			err := addRule(x.family, x.sysRule)
			if err != nil && x.family == unix.AF_INET6 && errors.Is(err, unix.EAFNOSUPPORT) {
				continue // a kernel without IPv6 leaks none
			}
			if err != nil {
				clearRules()
				return fmt.Errorf("rule %d: %w", x.prio, err)
			}
		}
		return nil
	}
}
