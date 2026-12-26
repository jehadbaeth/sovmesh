package engine

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Normally every device may reach every other one. The owner can limit a device,
// such as the one of a guest, to some devices and ports, and to a number of days.
//
// The hub keeps the rules. The receiver of a packet enforces them, because
// packets on a direct path never pass the hub. It lets answers through, so it
// remembers who has started talking. For a receiver that is too old for this, the
// hub enforces them instead, and such a pair gets no direct path at all.

const canRules = "rules"

type portRange [2]uint16

type grant struct {
	ID    byte        `json:"id,omitempty"`
	Net   string      `json:"net,omitempty"`   // instead of a device: netInternet or netHome
	Ports []portRange `json:"ports,omitempty"` // of TCP and UDP. None: all
}

// limit belongs to a device that may not reach everything.
type limit struct {
	To []grant `json:"to"`
}

const (
	netInternet = "internet"
	netHome     = "home"
)

func (l *limit) find(id byte, net string) *grant {
	if l == nil {
		return &grant{}
	}
	for i := range l.To {
		if l.To[i].ID == id && l.To[i].Net == net {
			return &l.To[i]
		}
	}
	return nil
}

func (l *limit) reaches(id byte) bool     { return l.find(id, "") != nil }
func (l *limit) reachesNet(n string) bool { return l.find(0, n) != nil }

// ports is what a receiver has to know: nil means no limit, an empty list means nothing.
func (l *limit) ports(id byte) []portRange {
	if l == nil {
		return nil
	}
	g := l.find(id, "")
	switch {
	case g == nil:
		return []portRange{}
	case len(g.Ports) == 0:
		return []portRange{{0, 65535}}
	}
	return g.Ports
}

// parseLimit reads "all", "none" or a list such as "media:8096,80-90 hub internet".
func parseLimit(words []string, number func(name string) (byte, bool)) (*limit, error) {
	if len(words) == 0 {
		return nil, errors.New("please say what the device may reach: all, none, or names such as media:8096")
	}
	if len(words) == 1 && words[0] == "all" {
		return nil, nil
	}
	l := &limit{To: []grant{}}
	if len(words) == 1 && words[0] == "none" {
		return l, nil
	}
	if len(words) > 32 {
		return nil, errors.New("too many rules")
	}
	for _, w := range words {
		name, ports, some := strings.Cut(w, ":")
		g := grant{}
		if id, ok := number(strings.TrimSuffix(name, nameSuffix)); ok {
			g.ID = id
		} else if name == netInternet || name == netHome {
			if g.Net = name; some {
				return nil, fmt.Errorf("%s cannot be limited to ports", name)
			}
		} else {
			return nil, fmt.Errorf("there is no device called %s", name)
		}
		for _, p := range strings.Split(ports, ",") {
			if !some {
				break
			}
			lo, hi, two := strings.Cut(p, "-")
			a, e1 := strconv.ParseUint(lo, 10, 16)
			b, e2 := a, error(nil)
			if two {
				b, e2 = strconv.ParseUint(hi, 10, 16)
			}
			if e1 != nil || e2 != nil || a == 0 || b < a || len(g.Ports) == 32 {
				return nil, fmt.Errorf("%q is not a port or a range of ports", p)
			}
			g.Ports = append(g.Ports, portRange{uint16(a), uint16(b)})
		}
		if l.find(g.ID, g.Net) != nil {
			return nil, fmt.Errorf("%s is there twice", name)
		}
		l.To = append(l.To, g)
	}
	return l, nil
}

// text is the opposite of parseLimit.
func (l *limit) text(name func(id byte) string) string {
	if l == nil {
		return "all"
	}
	var out []string
	for _, g := range l.To {
		t := g.Net
		if t == "" {
			t = name(g.ID)
		}
		for i, p := range g.Ports {
			sep := ","
			if i == 0 {
				sep = ":"
			}
			t += sep + strconv.Itoa(int(p[0]))
			if p[1] != p[0] {
				t += "-" + strconv.Itoa(int(p[1]))
			}
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, " ")
}

// --- enforcing

// flow is a conversation: who started it, with whom, and the ports.
type flow struct {
	from, to       byte
	proto          byte
	fromPort, port uint16
}

type guard struct {
	// wait is true until the hub has told us the rules for the first time.
	wait    atomic.Bool
	limited [256]atomic.Pointer[[]portRange] // on the hub: only for itself
	mu      sync.Mutex
	flows   map[flow]time.Time
	swept   time.Time
	dropped atomic.Uint64
	told    teller
}

const (
	flowFor  = 10 * time.Minute // longer than the usual keepalive of programs
	maxFlows = 20000
)

func (g *guard) set(id byte, p []portRange) {
	if p == nil {
		g.limited[id].Store(nil)
		return
	}
	g.limited[id].Store(&p)
}

func portsOf(p []byte) (src, dst uint16, ok bool) {
	h := int(p[0]&15) * 4
	if binary.BigEndian.Uint16(p[6:])&0x1fff != 0 || len(p) < h+4 || h < 20 {
		return 0, 0, false
	}
	return binary.BigEndian.Uint16(p[h:]), binary.BigEndian.Uint16(p[h+2:]), true
}

// note remembers that we, or a device behind us, talk to a limited device.
func (g *guard) note(p []byte) {
	if p[9] != 6 && p[9] != 17 {
		return
	}
	src, dst, ok := portsOf(p)
	if !ok {
		return
	}
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.flows == nil {
		g.flows = map[flow]time.Time{}
	}
	if now.Sub(g.swept) > time.Minute {
		g.swept = now
		for k, t := range g.flows {
			if now.Sub(t) > flowFor {
				delete(g.flows, k)
			}
		}
	}
	if len(g.flows) >= maxFlows { // many at once, or each new one would do this work again
		n := 0
		for k := range g.flows {
			delete(g.flows, k)
			if n++; n >= maxFlows/8 {
				break
			}
		}
	}
	k := flow{p[15], p[19], p[9], src, dst}
	// Only the start of a connection counts. Otherwise one that was open before
	// the device was limited would stay open.
	if _, known := g.flows[k]; known || p[9] == 17 || isSYN(p) {
		g.flows[k] = now
	}
}

// may tells whether a packet from a limited device may go on.
func (g *guard) may(p []byte, allowed []portRange) bool {
	switch p[9] {
	case 1: // ping, and messages about faults
		h := int(p[0]&15) * 4
		if len(p) <= h {
			return false
		}
		switch p[h] {
		case 0, 3, 11, 12: // answers and faults
			return true
		case 8:
			return len(allowed) > 0
		}
		return false
	case protoPing: // our own check, see about.go
		h := int(p[0]&15) * 4
		return len(allowed) > 0 || len(p) > h && p[h] == appPong
	case 6, 17:
	default:
		return len(allowed) == 1 && allowed[0] == portRange{0, 65535}
	}
	src, dst, ok := portsOf(p)
	if !ok { // the rest of a packet in pieces, worthless without the first one
		return len(allowed) > 0 && binary.BigEndian.Uint16(p[6:])&0x1fff != 0
	}
	if slices.ContainsFunc(allowed, func(r portRange) bool { return r[0] <= dst && dst <= r[1] }) {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	k := flow{p[19], p[15], p[9], dst, src}
	t, ok := g.flows[k]
	if ok = ok && time.Since(t) < flowFor; ok {
		g.flows[k] = time.Now()
	}
	return ok
}

// refused logs it, but not every packet.
func (g *guard) refused(p []byte) {
	g.dropped.Add(1)
	if n, now := g.told.tell(p[15]); now {
		_, dst, _ := portsOf(p)
		detail("rules", "refused %d packets of device %d, the last one to %d, protocol %d, port %d", n, p[15], p[19], p[9], dst)
	}
}

// incoming decides about a packet from another device for this one.
func (g *guard) incoming(p []byte) bool {
	if g.wait.Load() && p[15] != HubID {
		return false
	}
	l := g.limited[p[15]].Load()
	if l == nil || !tooShort(p) && g.may(p, *l) {
		return true
	}
	g.refused(p)
	return false
}

// outgoing is called for every packet that we send ourselves.
func (g *guard) outgoing(p []byte) {
	if g.limited[p[19]].Load() != nil {
		g.note(p)
	}
}

// passing decides on the hub about a packet between two devices.
func (h *hub) passing(p []byte) bool {
	r := h.rules.Load()
	if r == nil {
		return true
	}
	from, to := p[15], p[19]
	l := r.limits[from]
	// The conversation may have been started on the direct path, which we do not
	// see. A receiver that knows the limit of this very sender decides about it.
	// It can never be a new connection. Two devices that are hidden from each
	// other have no direct path, and the receiver was told nothing.
	if l == nil || !tooShort(p) && (h.st.route.guard.may(p, l.ports(to)) ||
		h.told[to].Load() && !r.hides(to, from) && !(p[9] == 6 && isSYN(p)) && p[9] != 1 && p[9] != protoPing) {
		if r.limits[to] != nil {
			h.st.route.guard.note(p) // only what goes on, or a guest could fill the table
		}
		return true
	}
	h.st.route.guard.refused(p)
	return false
}

// tooShort finds the first piece of a TCP packet that hides its flags. No honest
// system sends that.
func tooShort(p []byte) bool {
	h := int(p[0]&15) * 4
	return p[9] == 6 && binary.BigEndian.Uint16(p[6:])&0x1fff == 0 && len(p) < h+14
}

func isSYN(p []byte) bool {
	h := int(p[0]&15) * 4
	return len(p) > h+13 && p[h+13]&0x12 == 0x02
}

// ruleTable is what the hub needs for every packet, without a lock.
type ruleTable struct {
	limits [256]*limit
	knows  [256]bool // devices that enforce the rules themselves
}

// hides is the same as hides below, without a lock.
func (r *ruleTable) hides(me, other byte) bool {
	return !r.limits[me].reaches(other) || r.limits[me] != nil && !r.knows[other] || r.limits[other] != nil && !r.knows[me]
}

// spread brings the rules to where they are used. Callers hold h.mu.
func (h *hub) spread() {
	if h.st == nil {
		return
	}
	r, any := &ruleTable{}, false
	for id, m := range h.members {
		r.limits[id], r.knows[id] = m.limit, m.can(canRules)
		any = any || m.limit != nil
		h.st.route.guard.set(id, m.limit.ports(HubID))
	}
	if !any {
		r = nil
	}
	for i := range h.told { // until they have the next answer
		h.told[i].Store(false)
	}
	h.rules.Store(r)
	poke(h.reshare) // connections through the gateway may have to end
}

// hides tells whether me must not know about other: it may not reach it, or one
// of the two could not enforce the rules on a direct path.
func hides(me, other *member) bool {
	return !me.limit.reaches(other.ID) || me.limit != nil && !other.can(canRules) || other.limit != nil && !me.can(canRules)
}

// --- changing

// setAccess is "mesh access NAME all|none|TARGETS... [ends=UNIX SECONDS]".
func (d *daemon) setAccess(text string) error {
	words := strings.Fields(text)
	if len(words) < 2 {
		return errors.New("please give the name of a device and what it may reach")
	}
	name, words := words[0], words[1:]
	var ends time.Time
	if v, ok := strings.CutPrefix(words[len(words)-1], "ends="); ok {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n != 0 && time.Unix(n, 0).Before(time.Now()) {
			return errors.New("this end lies in the past")
		}
		if n != 0 {
			ends = time.Unix(n, 0)
		}
		words = words[:len(words)-1]
	}
	d.mu.Lock()
	h := d.hub
	d.mu.Unlock()
	if h == nil {
		return errors.New("this works only on the hub")
	}
	h.mu.Lock() // first, see the lock order in AGENTS.md
	defer h.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Devices = slices.Clone(c.Devices)
	index := func(name string) int {
		return slices.IndexFunc(c.Devices, func(v Device) bool { return v.Name == name })
	}
	i := index(name)
	if i < 0 {
		return fmt.Errorf("there is no device called %s", name)
	}
	l, err := parseLimit(words, func(s string) (byte, bool) {
		if s == "hub" || s == c.Name && s != "" {
			return HubID, true
		}
		if i := index(s); i >= 0 {
			return c.Devices[i].ID, true
		}
		return 0, false
	})
	if err != nil {
		return err
	}
	v := &c.Devices[i]
	if v.Admin && (l != nil || !ends.IsZero()) {
		return fmt.Errorf("%s may manage the mesh, so a limit would mean nothing. Take that right back first: sudo mesh admin -remove %s", name, name)
	}
	if l.reaches(v.ID) && l != nil {
		return errors.New("a device always reaches itself")
	}
	v.Limit, v.Ends = l, ends
	if err := d.save(c); err != nil {
		return err
	}
	if m := h.members[v.ID]; m != nil {
		m.limit, m.ends = l, ends
	}
	if p := h.pending[v.ID]; p != nil {
		p.Limit, p.Ends = l, ends
	}
	h.spread()
	log.Printf("%s may reach: %s, until %s", name, strings.Join(words, " "), endText(ends))
	return nil
}

func endText(t time.Time) string {
	if t.IsZero() {
		return "further notice"
	}
	return t.Format("2 Jan 2006 15:04")
}

// forget removes a device from the rules of the others.
func forget(all []Device, id byte) {
	for i := range all {
		if all[i].Limit != nil {
			l := *all[i].Limit
			l.To = slices.DeleteFunc(slices.Clone(l.To), func(g grant) bool { return g.Net == "" && g.ID == id })
			all[i].Limit = &l
		}
	}
}

// name of a device by number. Callers hold h.mu.
func (h *hub) nameOf(id byte) string {
	if id == HubID {
		return "hub"
	}
	if m := h.members[id]; m != nil {
		return m.Name
	}
	if p := h.pending[id]; p != nil {
		return p.Name
	}
	return fmt.Sprintf("device-%d", id)
}
