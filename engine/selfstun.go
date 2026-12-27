package engine

import (
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jehadbaeth/sovmesh/udp"
)

// helper is a UDP socket behind the same NAT as the tunnel port. It answers
// STUN requests, so the homelab can ask itself, through the provider's NAT,
// which external address its ports have. No outside server is involved. The
// requests are answered and repeated when lost, so they also keep the
// mappings open.
type helper struct {
	conn *net.UDPConn
	mu   sync.Mutex
	ext  netip.AddrPort // this helper's own external address
	wait map[udp.Txn]chan netip.AddrPort
}

func newHelper() *helper {
	h := &helper{conn: must(net.ListenUDP("udp4", nil)), wait: map[udp.Txn]chan netip.AddrPort{}}
	go h.read()
	return h
}

func (h *helper) external() netip.AddrPort {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ext
}

func (h *helper) setExternal(e netip.AddrPort) {
	h.mu.Lock()
	h.ext = e
	h.mu.Unlock()
}

func (h *helper) read() {
	buf := make([]byte, 1500)
	var window time.Time
	answered := 0
	for {
		n, src, err := h.conn.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		id, seen, question, ok := udp.Read(buf[:n])
		switch {
		case !ok:
		case question:
			// Devices ask here for their external address too. The answer is about
			// as small as the question, and a limit keeps strangers from using it.
			if now := time.Now(); now.Sub(window) > time.Second {
				window, answered = now, 0
			}
			if answered++; answered <= 2000 {
				_, _ = h.conn.WriteToUDPAddrPort(udp.Answer(id, src), src)
			}
		default:
			h.mu.Lock()
			ch := h.wait[id]
			h.mu.Unlock()
			select {
			case ch <- seen:
			default:
			}
		}
	}
}

// ask sends one request to all servers and returns the first answer. Several
// servers are used to search the port range after the ports were lost.
func (h *helper) ask(ctx context.Context, servers ...netip.AddrPort) (netip.AddrPort, error) {
	q, id := udp.Question()
	ch := make(chan netip.AddrPort, 1)
	h.mu.Lock()
	h.wait[id] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.wait, id)
		h.mu.Unlock()
	}()
	for {
		for _, s := range servers {
			_, _ = h.conn.WriteToUDPAddrPort(q, s)
		}
		select {
		case e := <-ch:
			return e, nil
		case <-ctx.Done():
			return netip.AddrPort{}, ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
}

func within(d time.Duration, f func(context.Context) (netip.AddrPort, error)) (netip.AddrPort, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	return f(ctx)
}

// The hub asks a public server for the home's IPv4 address only when it cannot
// find it out by itself. The server sees that address, but never any traffic.
const (
	DefaultStun = "stun.cloudflare.com:3478"
	NoStun      = "none"
)

// cleanStun checks what a person has typed. Empty means the default.
func cleanStun(s string) (string, error) {
	switch s = strings.ToLower(strings.TrimSpace(s)); {
	case s == "" || s == NoStun:
		return s, nil
	case !strings.Contains(s, ":"):
		s += ":3478"
	}
	host, port, err := net.SplitHostPort(s)
	if nr, e := strconv.ParseUint(port, 10, 16); err != nil || e != nil || nr == 0 || !stunHost.MatchString(host) {
		return "", errors.New("please give a server such as stun.example.org:3478, or none")
	}
	return s, nil
}

var stunHost = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]{0,250}[a-z0-9])?$`)

// holdPort keeps the tunnel port's mapping open and reports every change.
// last is the last known external address, or invalid on the very first start.
// lo to hi is the port block the provider gives this home. Ports outside it can
// belong to other customers and are never searched.
func holdPort(stun func() string, discover func(context.Context, netip.AddrPort) (netip.AddrPort, error), last netip.AddrPort, lo, hi uint16, changed func(netip.AddrPort, string)) (reflector func() netip.AddrPort) {
	a, b := newHelper(), newHelper()
	go keepPorts(a, b, stun, discover, last, lo, hi, changed)
	return a.external
}

// askAgain is how long to wait after a number of failed checks: not at all after
// the first one, because the provider may have changed the address.
func askAgain(fails int) time.Duration {
	if fails == 0 {
		return 0
	}
	return min(15*time.Minute, 15*time.Second<<min(fails, 10))
}

func keepPorts(a, b *helper, stun func() string, discover func(context.Context, netip.AddrPort) (netip.AddrPort, error), last netip.AddrPort, lo, hi uint16, changed func(netip.AddrPort, string)) {
	how := "own ports"
	var next time.Time // for the next question to the public server
	fails := 0
	// learn finds the helpers' external addresses: search the known port block
	// first, and use a public server only when the home IPv4 is not known.
	learn := func() bool {
		if last.IsValid() && lo > 0 && lo <= hi {
			var block []netip.AddrPort
			for p := lo; p <= hi; p++ {
				block = append(block, netip.AddrPortFrom(last.Addr(), p))
			}
			// b answers once a's search reaches it, and the other way round.
			b.setExternal(netip.AddrPort{})
			a.setExternal(netip.AddrPort{})
			// b must have an open port before a can find it
			_, _ = b.conn.WriteToUDPAddrPort([]byte{0}, block[0])
			ea, err := within(3*time.Second, func(c context.Context) (netip.AddrPort, error) { return a.ask(c, block...) })
			if err == nil {
				a.setExternal(ea)
				if eb, err := within(3*time.Second, func(c context.Context) (netip.AddrPort, error) { return b.ask(c, ea) }); err == nil {
					b.setExternal(eb)
					how = "own ports"
					return true
				}
			}
		}
		server := stun()
		if time.Now().Before(next) {
			return false
		}
		if server == NoStun {
			return false // the hub is reachable over IPv6 only, until a port in the block answers
		}
		for _, h := range []*helper{a, b} {
			e, err := within(6*time.Second, func(c context.Context) (netip.AddrPort, error) {
				host, port, err := net.SplitHostPort(server)
				if err != nil {
					return netip.AddrPort{}, err
				}
				nr, err := strconv.ParseUint(port, 10, 16)
				if err != nil {
					return netip.AddrPort{}, err
				}
				ips, err := net.DefaultResolver.LookupNetIP(c, "ip4", host)
				if err != nil {
					return netip.AddrPort{}, err
				}
				return h.ask(c, netip.AddrPortFrom(ips[0].Unmap(), uint16(nr)))
			})
			if err != nil {
				log.Print("no address yet: ", err)
				return false
			}
			h.setExternal(e)
		}
		how = "public STUN"
		return true
	}
	for ready := false; ; {
		start := time.Now()
		if !ready {
			ready = learn()
		}
		// Also without news the checks go on. They keep the ports open.
		if ready || a.external().IsValid() && b.external().IsValid() {
			ea, errA := within(4*time.Second, func(c context.Context) (netip.AddrPort, error) { return a.ask(c, b.external()) })
			eb, errB := within(4*time.Second, func(c context.Context) (netip.AddrPort, error) { return b.ask(c, a.external()) })
			e, errT := within(4*time.Second, func(c context.Context) (netip.AddrPort, error) { return discover(c, a.external()) })
			if bad := errA != nil || errB != nil || errT != nil; bad && !ready {
				time.Sleep(max(time.Second, keepEvery-time.Since(start)))
				continue
			} else if bad {
				log.Printf("check failed (helpers %v %v, tunnel %v), learning again", errA, errB, errT)
				ready = false
				// Some routers never let us reach our own outer address. Then every
				// check fails, and we would ask the public server for ever.
				if how == "public STUN" {
					next = time.Now().Add(askAgain(fails))
					fails++
				}
				continue
			}
			ready, fails, next = true, 0, time.Time{}
			a.setExternal(ea)
			b.setExternal(eb)
			if e != last {
				changed(e, how)
				last = e
			}
		}
		time.Sleep(max(time.Second, keepEvery-time.Since(start)))
	}
}
