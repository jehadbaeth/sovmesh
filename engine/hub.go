package engine

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"
)

type syncRequest struct {
	Addrs  []netip.AddrPort `json:"addrs"`  // LAN and IPv6
	Public netip.AddrPort   `json:"public"` // external IPv4
	Direct []byte           `json:"direct"` // peers with a working direct path
}

type peerInfo struct {
	ID     byte             `json:"id"`
	Name   string           `json:"name"`
	Key    string           `json:"key"`
	Online bool             `json:"online"`
	Addrs  []netip.AddrPort `json:"addrs"`
	Public netip.AddrPort   `json:"public"`
}

type raceOrder struct {
	Peer  byte    `json:"peer"`
	Nr    int     `json:"nr"`
	InMS  int64   `json:"in_ms"` // relative, so clocks do not have to agree
	Token [8]byte `json:"token"` // the same for both devices
}

type syncReply struct {
	SeenAt    string           `json:"seen_at"`
	Reflector netip.AddrPort   `json:"reflector"` // tells a device its external IPv4
	HubAddrs  []netip.AddrPort `json:"hub_addrs"`
	Peers     []peerInfo       `json:"peers"`
	Races     []raceOrder      `json:"races"`
	Block     [2]uint16        `json:"block"` // ports the home's provider uses
}

type member struct {
	peerInfo
	seen   time.Time
	direct []byte
	known  netip.AddrPort // last public address that was not empty
}

type pair struct {
	token    [8]byte
	nr       int
	fails    int
	start    time.Time
	notUntil time.Time
}

// hub knows every device's addresses and tells pairs when to start together.
type hub struct {
	mu        sync.Mutex
	members   map[byte]*member
	pairs     map[[2]byte]*pair
	st        *station
	pending   map[byte]*Device     // waiting for their first contact
	joined    func(d Device) error // stores a device that has joined
	block     [2]uint16
	seenAt    func(id byte) string
	addrs     func() []netip.AddrPort
	reflector func() netip.AddrPort
}

const (
	onlineFor = 12 * time.Second
	raceLead  = 2500 * time.Millisecond // both devices ask once a second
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
	fresh := !slices.Equal(me.Addrs, q.Addrs) || me.Public != q.Public
	// A public address that was only missing for a moment is not a move.
	moved := me.Addrs != nil && !slices.Equal(me.Addrs, q.Addrs) || me.known.IsValid() && q.Public.IsValid() && me.known != q.Public
	if q.Public.IsValid() {
		me.known = q.Public
	}
	me.Addrs, me.Public, me.direct, me.seen = q.Addrs, q.Public, q.Direct, now
	r := syncReply{SeenAt: h.seenAt(id), Reflector: h.reflector(), HubAddrs: h.addrs(), Block: h.block}
	for _, m := range h.members {
		if m.ID == id {
			continue
		}
		m.Online = now.Sub(m.seen) < onlineFor
		r.Peers = append(r.Peers, m.peerInfo)
		k := [2]byte{min(id, m.ID), max(id, m.ID)}
		p := h.pairs[k]
		if p == nil {
			p = &pair{}
			h.pairs[k] = p
		}
		if moved && now.After(p.start) {
			p.fails, p.start, p.notUntil = 0, time.Time{}, time.Time{} // the old race is worthless
		} else if fresh {
			p.fails, p.notUntil = 0, p.start.Add(raceFor) // new addresses, new chance
		}
		if !m.Online {
			continue
		}
		if slices.Contains(me.direct, m.ID) && slices.Contains(m.direct, id) {
			// Reports from before a race and from its first moments are about the
			// old path. After that: race at once when the path breaks.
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
	return r, nil
}

func (h *hub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /join", h.serveJoin)
	mux.HandleFunc("POST /sync", func(w http.ResponseWriter, r *http.Request) {
		// WireGuard has checked the source address, so it identifies the device.
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		a, err := netip.ParseAddr(host)
		var q syncRequest
		if err != nil || !a.Is4() || json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&q) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if len(q.Addrs) > 16 {
			q.Addrs = q.Addrs[:16]
		}
		rep, err := h.sync(a.As4()[3], q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(rep)
	})
	return mux
}
