package engine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type syncRequest struct {
	Addrs  []netip.AddrPort `json:"addrs"`          // LAN and IPv6
	Public netip.AddrPort   `json:"public"`         // external IPv4
	Direct []byte           `json:"direct"`         // peers with a working direct path
	Rest   []byte           `json:"rest,omitempty"` // peers this phone needs no direct path to now
	// A phone in a pocket lets the hub hold the answer until there is news,
	// compared with the state Tag, or until this time is over.
	WaitMS int64    `json:"wait_ms,omitempty"`
	Tag    string   `json:"tag,omitempty"`
	About  About    `json:"about,omitzero"`
	Can    []string `json:"can,omitempty"`   // see abilities
	Cards  []string `json:"cards,omitempty"` // hardware addresses, to wake this device
	// Web pages on this computer. The list only when the hub does not have it yet.
	PagesTag string     `json:"pages_tag,omitempty"`
	Pages    *[]Service `json:"pages,omitempty"`
}

// abilities is what this version can do, for others that may be older.
var abilities = []string{canQuantum, canRules, canFiles, canWake, canShare, canPages}

type peerInfo struct {
	ID       byte             `json:"id"`
	Name     string           `json:"name"`
	Key      string           `json:"key"`
	Online   bool             `json:"online"`
	Addrs    []netip.AddrPort `json:"addrs"`
	Public   netip.AddrPort   `json:"public"`
	Rest     bool             `json:"rest,omitempty"`      // no direct path wanted now
	LastSeen int64            `json:"last_seen,omitempty"` // Unix seconds, only while offline
	About    About            `json:"about,omitzero"`
	Ports    []portRange      `json:"ports,omitzero"`   // it may reach only these ports of us. Missing: all
	Access   string           `json:"access,omitempty"` // its rules, only for admins
	Ends     int64            `json:"ends,omitempty"`   // and until when, Unix seconds
	Can      []string         `json:"can,omitempty"`
	Wakes    bool             `json:"wakes,omitempty"`   // the hub can wake it
	Quantum  bool             `json:"quantum,omitempty"` // its connection with the hub is protected
	Secret   []byte           `json:"secret,omitempty"`  // for the direct path, see quantum.go
	Services []Service        `json:"services,omitempty"`
}

type raceOrder struct {
	Peer  byte    `json:"peer"`
	Nr    int     `json:"nr"`
	InMS  int64   `json:"in_ms"` // relative, so clocks do not have to agree
	Token [8]byte `json:"token"` // the same for both devices
}

// invite is a code that nobody has used yet. Admins see it, never the code itself.
type invite struct {
	ID     byte   `json:"id"`
	Name   string `json:"name"`
	Until  int64  `json:"until"` // Unix seconds
	Access string `json:"access,omitempty"`
	Ends   int64  `json:"ends,omitempty"`
}

type syncReply struct {
	SeenAt    string           `json:"seen_at"`
	Reflector netip.AddrPort   `json:"reflector"` // tells a device its external IPv4
	HubAddrs  []netip.AddrPort `json:"hub_addrs"`
	Peers     []peerInfo       `json:"peers"`
	Races     []raceOrder      `json:"races"`
	Block     [2]uint16        `json:"block"` // ports the home's provider uses
	Tag       string           `json:"tag"`
	HeldMS    int64            `json:"held_ms"`
	Hub       About            `json:"hub"`
	HubName   string           `json:"hub_name,omitempty"`
	Name      string           `json:"name,omitempty"`     // of the asking device
	Admin     bool             `json:"admin,omitempty"`    // whether it may manage the mesh
	Share     Share            `json:"share,omitzero"`     // see gateway.go
	Services  []Service        `json:"services,omitempty"` // web pages on the hub
	Limited   bool             `json:"limited,omitempty"`  // the asking device may not reach everything
	Ends      int64            `json:"ends,omitempty"`     // and is removed then, Unix seconds
	Can       []string         `json:"can,omitempty"`      // the hub
	Invites   []invite         `json:"invites,omitempty"`  // only for admins
	PagesTag  string           `json:"pages_tag,omitempty"`
	Shut      []uint16         `json:"shut,omitempty"` // pages of the asking computer that others cannot reach
}

type member struct {
	peerInfo
	seen      time.Time
	direct    []byte
	rest      []byte
	asked     int // number of the newest question
	admin     bool
	abilities []string
	cards     []string
	limit     *limit
	ends      time.Time
	secrets   secretStore
	secretAt  time.Time      // when WireGuard got one for the first time
	changed   time.Time      // when it last told something new about itself
	offered   time.Time      // when it last made an offer, see quantum.go
	known     netip.AddrPort // last public address that was not empty
	told      toldPages
}

type pair struct {
	token     [8]byte
	nr        int
	fails     int
	start     time.Time
	notUntil  time.Time
	secret    secret
	secretAt  time.Time
	sealed    [2][]byte // for the lower and the higher number
	sealedFor [2]secret
}

// hub knows every device's addresses and tells pairs when to start together.
type hub struct {
	mu          sync.Mutex
	members     map[byte]*member
	pairs       map[[2]byte]*pair
	st          *station
	pending     map[byte]*Device       // waiting for their first contact
	joined      func(d Device) error   // stores a device that has joined
	about       func(id byte, a About) // stores what a device says about itself
	me          About
	name        string // of the hub itself
	keepSecrets func(id byte, s secretStore) error
	share       Share
	reshare     chan struct{} // something about it has changed
	pages       *pages
	keepCards   func(id byte, cards []string)
	rules       atomic.Pointer[ruleTable]             // nil: no device is limited
	told        [256]atomic.Bool                      // who has the present rules
	manage      func(op, text string) (string, error) // changes the list for an admin
	checkPin    func(id byte, pin string) error
	pinSet      bool
	block       [2]uint16
	seenAt      func(id byte) string
	addrs       func() []netip.AddrPort
	reflector   func() netip.AddrPort
}

const (
	changeEvery = 10 * time.Second
	onlineFor   = 12 * time.Second
	raceLead    = 2500 * time.Millisecond // both devices ask once a second
)

var raceWait = []time.Duration{2, 5, 10, 30, 60, 120, 300} // seconds between failed races

func (h *hub) sync(id byte, q syncRequest) (syncReply, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	me := h.members[id]
	if me == nil {
		return syncReply{}, fmt.Errorf("unknown device %d", id)
	}
	now := time.Now()
	// All this is stored or passed on to the others, so not at every question.
	c, can := cleanHardware(q.Cards), cleanWords(q.Can)
	a := q.About.clean()
	newAbout, newCards := a != (About{}) && a != me.About, len(c) > 0 && !slices.Equal(c, me.cards)
	if (newAbout || newCards || !slices.Equal(me.abilities, can)) && now.Sub(me.changed) > changeEvery {
		me.changed = now
		if newAbout {
			me.About = a
			h.about(id, a)
		}
		if newCards {
			me.cards = c
			h.keepCards(id, c)
		}
		if !slices.Equal(me.abilities, can) {
			me.abilities = can
			h.spread()
		}
	}
	q.Addrs = slices.DeleteFunc(q.Addrs, func(a netip.AddrPort) bool { return !h.worthTrying(a) })
	if q.Public.IsValid() && !h.worthTrying(q.Public) {
		q.Public = netip.AddrPort{}
	}
	fresh := !slices.Equal(me.Addrs, q.Addrs) || me.Public != q.Public
	// A public address that was only missing for a moment is not a move.
	moved := me.Addrs != nil && !slices.Equal(me.Addrs, q.Addrs) || me.known.IsValid() && q.Public.IsValid() && me.known != q.Public
	if q.Public.IsValid() {
		me.known = q.Public
	}
	if me.seen.IsZero() || now.Sub(me.seen) >= onlineFor {
		log.Printf("%s is online", me.Name)
	}
	if fresh {
		detail("hub", "%s: public %s, addresses %v, seen at %s, moved %v", me.Name, q.Public, q.Addrs, h.seenAt(id), moved)
	}
	me.Addrs, me.Public, me.direct, me.rest, me.seen = q.Addrs, q.Public, q.Direct, q.Rest, now
	r := syncReply{SeenAt: h.seenAt(id), Reflector: h.reflector(), HubAddrs: h.addrs(), Block: h.block, Hub: h.me, HubName: h.name, Name: me.Name, Admin: me.admin && h.pinSet, Can: abilities}
	r.Services, r.Share = h.servicesFor(me.limit), h.shareFor(me.limit)
	if q.Pages != nil {
		me.told.take(q.PagesTag, *q.Pages, now)
	}
	r.PagesTag = me.told.tag
	_, r.Shut = me.told.reachable()
	if r.Limited = me.limit != nil; !me.ends.IsZero() {
		r.Ends = me.ends.Unix()
	}
	if r.Admin {
		r.Invites = h.invites(now)
	}
	made := h.st.handshakes()
	for _, m := range h.members {
		if m.ID == id {
			continue
		}
		m.Online = now.Sub(m.seen) < onlineFor
		if hides(me, m) {
			continue
		}
		i := m.peerInfo
		i.Ports, i.Can = m.limit.ports(id), m.abilities
		if m.limit == nil { // a guest could give a page a name that others trust
			i.Services, _ = m.told.reachable()
			i.Services = allowed(i.Services, me.limit, m.ID)
		}
		i.Wakes = len(m.cards) > 0 && me.limit == nil
		if me.admin && (m.limit != nil || !m.ends.IsZero()) {
			i.Access = m.limit.text(h.nameOf)
			if !m.ends.IsZero() {
				i.Ends = m.ends.Unix()
			}
		}
		i.Quantum = protected(made, m.Key, m.secretAt)
		i.Rest = slices.Contains(m.rest, id) || slices.Contains(q.Rest, m.ID) || hides(m, me)
		if !m.Online && !m.seen.IsZero() {
			i.LastSeen = m.seen.Unix()
		}
		k := [2]byte{min(id, m.ID), max(id, m.ID)}
		p := h.pairs[k]
		if p == nil {
			p = &pair{}
			h.pairs[k] = p
		}
		i.Secret = h.pairSecret(p, me, m, now)
		r.Peers = append(r.Peers, i)
		if moved && now.After(p.start) {
			p.fails, p.start, p.notUntil = 0, time.Time{}, time.Time{} // the old race is worthless
		} else if fresh {
			p.fails, p.notUntil = 0, p.start.Add(raceFor) // new addresses, new chance
		}
		if i.Rest {
			p.fails, p.start, p.notUntil = 0, time.Time{}, time.Time{} // race at once when it is needed
			continue
		}
		if !m.Online {
			continue
		}
		if slices.Contains(me.direct, m.ID) && slices.Contains(m.direct, id) {
			// Reports from before a race and from its first moments are about the
			// old path. After that: race at once when the path breaks.
			if p.fails > 0 {
				detail("hub", "%s and %s are connected directly", me.Name, m.Name)
			}
			if now.After(p.start.Add(2500 * time.Millisecond)) {
				p.fails, p.start, p.notUntil = 0, time.Time{}, time.Time{}
			}
			continue
		}
		if now.After(p.start.Add(raceFor)) && now.After(p.notUntil) {
			p.nr++
			_, _ = rand.Read(p.token[:])
			p.start = now.Add(raceLead)
			p.notUntil = p.start.Add(raceFor + raceWait[min(p.fails, len(raceWait)-1)]*time.Second)
			p.fails++
			log.Printf("race %d between %s and %s", p.nr, me.Name, m.Name)
		}
		if in := p.start.Sub(now); in > 0 {
			r.Races = append(r.Races, raceOrder{m.ID, p.nr, in.Milliseconds(), p.token})
		}
	}
	slices.SortFunc(r.Peers, func(a, b peerInfo) int { return int(a.ID) - int(b.ID) })
	b, _ := json.Marshal([]any{r.Reflector, r.HubAddrs, r.Peers, r.Block, r.Hub, r.HubName, r.Name, r.Admin, r.Limited, r.Ends, r.Services, r.Share, r.Invites, r.PagesTag, r.Shut})
	sum := sha256.Sum256(b)
	r.Tag = hex.EncodeToString(sum[:8])
	h.told[id].Store(true)
	return r, nil
}

// worthTrying keeps a device from sending the others to addresses that can never
// be its own. In tests everything runs on one computer.
func (h *hub) worthTrying(a netip.AddrPort) bool {
	ip := a.Addr().Unmap()
	if ip.IsLoopback() {
		return slices.ContainsFunc(h.addrs(), func(o netip.AddrPort) bool { return o.Addr().IsLoopback() })
	}
	return a.Port() != 0 && ip.IsGlobalUnicast() && !(ip.Is4() && inMesh(ip))
}

// invites lists the open invitations. The hub's lock is held.
func (h *hub) invites(now time.Time) (out []invite) {
	for id, d := range h.pending {
		if now.After(d.Until) || d.joinedKey != "" {
			continue
		}
		i := invite{ID: id, Name: d.Name, Until: d.Until.Unix()}
		if d.Limit != nil || !d.Ends.IsZero() {
			i.Access = d.Limit.text(h.nameOf)
		}
		if !d.Ends.IsZero() {
			i.Ends = d.Ends.Unix()
		}
		out = append(out, i)
	}
	slices.SortFunc(out, func(a, b invite) int { return int(a.ID) - int(b.ID) })
	return
}

const maxHold = 2 * time.Minute

// hold answers when there is news for the device. A newer question of the same
// device ends an older one, whose addresses may be out of date.
func (h *hub) hold(ctx context.Context, id byte, q syncRequest) (syncReply, error) {
	h.mu.Lock()
	nr := 0
	if m := h.members[id]; m != nil {
		m.asked++
		nr = m.asked
	}
	h.mu.Unlock()
	start := time.Now()
	wait := min(time.Duration(q.WaitMS)*time.Millisecond, maxHold)
	for {
		r, err := h.sync(id, q)
		r.HeldMS = time.Since(start).Milliseconds()
		if err != nil || len(r.Races) > 0 || r.Tag != q.Tag || time.Since(start) >= wait {
			return r, err
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		h.mu.Lock()
		m := h.members[id]
		old := m != nil && m.asked != nr
		h.mu.Unlock()
		if old {
			return r, errors.New("replaced by a newer question")
		}
	}
}

func (h *hub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /join", h.serveJoin)
	mux.HandleFunc("POST /manage/{op}", h.serveManage)
	mux.HandleFunc("POST /wake", h.serveWake)
	mux.HandleFunc("POST /icon", h.serveIcon)
	mux.HandleFunc("POST /quantum/offer", h.serveOffer)
	mux.HandleFunc("POST /quantum/commit", h.serveCommit)
	mux.HandleFunc("POST /sync", func(w http.ResponseWriter, r *http.Request) {
		// WireGuard has checked the source address, so it identifies the device.
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		a, err := netip.ParseAddr(host)
		var q syncRequest
		if err != nil || !a.Is4() || json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&q) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(q.Addrs) > 16 {
			q.Addrs = q.Addrs[:16]
		}
		rep, err := h.hold(r.Context(), a.As4()[3], q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(rep)
	})
	return mux
}
