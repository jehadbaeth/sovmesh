package engine

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Finding is one result of the network check, in words for people who do not
// know what a router does.
type Finding struct {
	Level string `json:"level"` // good, info or bad
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	Fix   string `json:"fix,omitempty"` // what a person can do
}

func (d *daemon) check() (out []Finding) {
	add := func(level, title, text, fix string) { out = append(out, Finding{level, title, text, fix}) }
	d.mu.Lock()
	h, n, starting, problem := d.hub, d.node, d.starting, d.problem
	d.mu.Unlock()
	switch {
	case problem != "":
		add("bad", "The network could not be set up", problem, "Please switch sovmesh off and on again. If that does not help, restart this device.")
		return
	case !starting.IsZero():
		add("info", "The network is still being set up", fmt.Sprintf("It started %s ago.", time.Since(starting).Round(time.Second)), "Please wait a little. On Windows the first time can take some minutes.")
		return
	case h != nil:
		d.checkHub(h, add)
	case n != nil:
		n.checkNode(add)
	default:
		add("info", "This device is not connected", "", "Join a mesh, or switch the connection on.")
		return
	}
	if i := sleepsDeaf(); i != "" {
		add("info", "This computer cannot be woken from afar", fmt.Sprintf("Its network card %s does not listen while the computer sleeps.", i), fmt.Sprintf("Only if you want this: switch on “Wake on LAN” in the BIOS, and in the system with: sudo ethtool -s %s wol g", i))
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return rank(a.Level) - rank(b.Level) })
	return
}

func rank(l string) int { return slices.Index([]string{"bad", "info", "good"}, l) }

// hasV4 tells whether the system knows a way out over IPv4. Connecting a UDP
// socket only looks up the route, nothing is sent. Local addresses alone would
// not do: mobile networks often have only IPv6 and translate.
var hasV4 = func() bool {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return false
	}
	c.Close()
	return true
}

const routerV6 = "In the router at home, allow incoming UDP to the computer that is always on, for IPv6. Many routers call this “IPv6 host exposure” or “pinhole”."

func (n *node) checkNode(add func(level, title, text, fix string)) {
	eps := n.endpoints()
	locals := n.locals()
	has6 := slices.ContainsFunc(locals, func(a netip.AddrPort) bool { return a.Addr().Is6() })
	n.mu.Lock()
	defer n.mu.Unlock()
	hub := cmp.Or(n.st.HubName, "the computer at home")
	hk, _ := keyHex(n.st.HubKey)
	at, _ := netip.ParseAddrPort(eps[hk])
	hub6 := slices.ContainsFunc(n.st.HubAddrs, func(a netip.AddrPort) bool { return a.Addr().Is6() })
	hub4 := slices.ContainsFunc(n.st.HubAddrs, func(a netip.AddrPort) bool { return a.Addr().Is4() && !a.Addr().IsPrivate() })
	if !n.hubOK() {
		fix := "Check that it is on and has internet."
		if has6 && hub6 {
			fix += " If it is, its router may block connections from outside. " + routerV6
		} else if !hub4 {
			fix += " This network has no IPv6, and the IPv4 address of your home is not known. Try another network."
		}
		add("bad", fmt.Sprintf("No connection to %v", hub), fmt.Sprintf("Known addresses that were tried: %d.", len(n.st.HubAddrs)), fix)
	} else {
		how := map[bool]string{true: "The connection goes over IPv6.", false: "The connection goes over IPv4."}[at.Addr().Is6()]
		if at.Addr().IsPrivate() {
			how = "The connection goes inside your home network."
		}
		add("good", fmt.Sprintf("Connected to %v", hub), how, "")
	}
	if has6 {
		add("good", "This network has IPv6", "Devices can reach each other without tricks.", "")
	} else {
		add("info", "This network has no IPv6", "It works, but a direct connection to other devices is harder.", "If this is your own router, switch IPv6 on.")
	}
	seen, err := netip.ParseAddrPort(n.seenAt)
	switch {
	case has6 && !hasV4():
		add("bad", "This network gave your device no IPv4 address", "The mesh works over IPv6, but some websites, such as GitHub, will not open.", "Switch Wi-Fi off and on again. If that does not help, the router or access point does not hand out addresses (DHCP). Use another Wi-Fi, or restart it.")
	case n.hubOK() && at.Addr().IsPrivate(): // at home nobody needs a public address
	case !n.public.IsValid() && n.reflector.IsValid():
		add("info", "IPv4 is blocked or very strict here", "The home could not be asked for the public address of this network.", "Some hotels and companies block such traffic. Mobile data may work better.")
	case n.public.IsValid() && err == nil && seen.Addr().Is4() && !seen.Addr().IsPrivate() && seen != n.public:
		add("info", "The router here is strict", "It uses another port for every partner. Two devices behind such routers can only meet over IPv6 or through home.", "Nothing to do. If it is your own router, a setting called “full cone NAT” helps.")
	case n.public.IsValid():
		add("good", "IPv4 works", "The router here keeps its ports, so direct connections are possible.", "")
	}
	for _, id := range slices.Sorted(mapKeys(n.peers)) {
		p := n.peers[id]
		failed := p.failed
		if p.active { // the newest try is still going on
			failed--
		}
		switch {
		case !p.info.Online || n.resting(id):
		case p.direct:
			add("good", fmt.Sprintf("%s is connected directly", p.info.Name), fmt.Sprintf("A message takes %d ms there and back.", max(1, p.rtt.Milliseconds())), "")
		case len(p.info.Ports) == 0 && p.info.Ports != nil:
		case p.info.Rest:
			add("good", fmt.Sprintf("%s is resting", p.info.Name), "Its direct connection is closed to save battery. It comes back by itself when it is used.", "")
		case failed <= 0:
			add("info", fmt.Sprintf("%s goes through home", p.info.Name), "A direct connection is about to be tried.", "Wait a minute and check again.")
		default:
			peer6 := slices.ContainsFunc(p.info.Addrs, func(a netip.AddrPort) bool { return a.Addr().Is6() })
			why, fix := "", ""
			switch {
			case has6 && peer6:
				why, fix = "Both have IPv6, but a router or firewall between them drops the packets.", "Allow UDP in the firewall of both devices. In a router at home, allow outgoing and incoming UDP for IPv6."
			case !p.info.Public.IsValid():
				why, fix = fmt.Sprintf("The network of %s shows no public address for IPv4.", p.info.Name), "Try it in another network, or switch IPv6 on there."
			default:
				why, fix = "At least one of the two routers is too strict for IPv4.", "Switch IPv6 on in both networks if you can."
			}
			add("info", fmt.Sprintf("%s goes through home", p.info.Name), fmt.Sprintf("Failed tries for a direct connection: %d. ", failed)+why+" It works, but it is slower.", fix)
		}
	}
	n.wayMu.Lock()
	defer n.wayMu.Unlock()
	type sum struct{ lost, all int }
	cards := map[string]sum{}
	for w, s := range n.ways {
		if len(s.results) >= 20 && s.lost() < len(s.results) && w.to.IsValid() {
			c := cards[s.name]
			cards[s.name] = sum{c.lost + s.lost(), c.all + len(s.results)}
		}
	}
	for _, name := range slices.Sorted(mapKeys(cards)) {
		if c := cards[name]; c.lost*100 > c.all*3 {
			add("bad", fmt.Sprintf("The network card %s loses packets", name), fmt.Sprintf("Lost: %d of %d.", c.lost, c.all), "With Wi-Fi: move closer to the router, or use the 5 GHz network or a cable.")
		}
	}
	if n.limited {
		add("info", "This device may not reach everything", "The owner of the mesh has set this.", "")
	}
	if !n.hubCan(canQuantum) && n.hubOK() {
		add("info", fmt.Sprintf("%v has an older version", hub), "Files, limits and protection from future quantum computers need the new one.", fmt.Sprintf("Update sovmesh on %v.", hub))
	}
}

func (d *daemon) checkHub(h *hub, add func(level, title, text, fix string)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var v6, v4, ext bool
	for _, a := range h.addrs() {
		v6 = v6 || a.Addr().Is6()
		v4 = v4 || a.Addr().Is4() && a.Addr().IsPrivate()
		ext = ext || a.Addr().Is4() && !a.Addr().IsPrivate()
	}
	eps, now := h.st.endpoints(), time.Now()
	on, from6, from4 := 0, 0, 0
	for _, m := range h.members {
		k, _ := keyHex(m.Key)
		a, err := netip.ParseAddrPort(eps[k])
		if now.Sub(m.seen) > onlineFor || err != nil {
			continue
		}
		on++
		if a.Addr().Is6() {
			from6++
		} else if !a.Addr().IsPrivate() {
			from4++
		}
	}
	if !v4 && !v6 {
		add("bad", "This computer has no network", "", "Check its cable or Wi-Fi.")
		return
	}
	switch {
	case from6 > 0:
		add("good", "Reachable from outside over IPv6", "A device uses it right now.", "")
	case v6:
		add("info", "IPv6 is there", "No device uses it at the moment, so it is not proven that the router lets them in.", "Try it with a phone on mobile data. If it cannot connect: "+routerV6)
	default:
		add("info", "This home has no IPv6", "Devices can only come in over IPv4.", "Switch IPv6 on in the router if it offers that.")
	}
	switch {
	case from4 > 0:
		add("good", "Reachable from outside over IPv4", "A device uses it right now.", "")
	case ext:
		add("good", "The public IPv4 address of this home is known", "Devices try it too.", "")
	case v6:
		add("info", "The public IPv4 address of this home is not known", "Devices in networks without IPv6 cannot come in.", fmt.Sprintf("Allow a public server to tell it: sudo mesh stun %s", DefaultStun))
	default:
		add("bad", "Nobody can come in from outside", "There is no IPv6, and the public IPv4 address is not known.", fmt.Sprintf("Allow a public server to tell it: sudo mesh stun %s", DefaultStun))
	}
	add("info", fmt.Sprintf("Devices here now: %d of %d", on, len(h.members)), "", "")
	if f, x := h.st.route.forwarded.Load(), h.st.route.dropped.Load(); x > 0 && x*100 > f {
		add("bad", "This computer is too slow for the traffic", fmt.Sprintf("It has dropped %d of %d packets between devices.", x, f+x), "Use a cable instead of Wi-Fi for it.")
	}
}

func mapKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

var hardwareAddr = regexp.MustCompile(`(?i)\b([0-9a-f]{2}:){5}[0-9a-f]{2}\b`)

// report is a text to send to somebody who helps. Public addresses are masked,
// and devices, computers and the inbox get numbers instead of names.
func (d *daemon) report() string {
	s := d.status()
	var b strings.Builder
	fmt.Fprintf(&b, "sovmesh %s, %s %s, %s\nrole %s, hub reachable %v, address %s\n\n", Version, s.Me.OS, runtime.GOARCH, time.Now().Format(time.RFC3339), s.Role, s.HubOK, s.Address)
	all := s.Devices
	if s.Hub != nil {
		all = append([]DeviceStatus{*s.Hub}, all...)
	}
	for _, v := range all {
		fmt.Fprintf(&b, "%s %s: %s, %d ms, %s %s, pq %v, sent %d, received %d\n", v.Name, v.Address, v.State, v.RTTms, v.OS, v.Version, v.Quantum, v.Sent, v.Received)
	}
	b.WriteString("\nCheck:\n")
	for _, f := range d.check() {
		fmt.Fprintf(&b, "%-4s %s. %s\n", f.Level, f.Title, f.Text)
	}
	ifs, _ := net.Interfaces()
	b.WriteString("\nNetwork cards:\n")
	for _, i := range ifs {
		as, _ := i.Addrs()
		fmt.Fprintf(&b, "%s, %s, mtu %d, %v\n", i.Name, i.Flags, i.MTU, as)
	}
	b.WriteString("\nNewest log:\n" + book.tail(1500) + "\n")
	return d.hideNames(maskAll(b.String()), all, s)
}

func (d *daemon) hideNames(text string, all []DeviceStatus, s Status) string {
	text = hardwareAddr.ReplaceAllString(text, "xx:xx:xx:xx:xx:xx")
	type swap struct{ old, new string }
	var swaps []swap
	add := func(old, new string) {
		if len(old) > 1 && old != "hub" {
			swaps = append(swaps, swap{old, new})
		}
	}
	for _, v := range all {
		id := v.Address[strings.LastIndexByte(v.Address, '.')+1:]
		add(v.Host, "host-"+id)
		add(v.Name, "device-"+id)
	}
	add(s.Me.Host, "this-host")
	add(s.Name, "this-device")
	for i, f := range d.files().list() {
		add(f.Name, fmt.Sprintf("file-%d", i))
	}
	slices.SortStableFunc(swaps, func(a, b swap) int { return len(b.old) - len(a.old) }) // long names first
	for _, x := range swaps {
		re, err := regexp.Compile(`(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(x.old) + `($|[^\pL\pN])`)
		if err != nil {
			continue
		}
		for range 2 { // neighbours share the character between them
			text = re.ReplaceAllString(text, "${1}"+x.new+"${2}")
		}
	}
	return text
}

// newer compares versions such as 0.10.0 and 0.9.2.
func newer(a, b string) bool {
	x, y := versionOf(a), versionOf(b)
	return x != nil && y != nil && slices.Compare(x, y) > 0
}

func versionOf(s string) (v []int) {
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		v = append(v, n)
	}
	if len(v) != 3 {
		return nil
	}
	return
}
