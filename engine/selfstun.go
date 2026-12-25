package engine

import (
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/pion/stun/v3"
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
	wait map[[stun.TransactionIDSize]byte]chan netip.AddrPort
}

func newHelper() *helper {
	h := &helper{conn: must(net.ListenUDP("udp4", nil)), wait: map[[stun.TransactionIDSize]byte]chan netip.AddrPort{}}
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
		m := &stun.Message{Raw: append([]byte(nil), buf[:max(n, 0)]...)}
		if err != nil || !stun.IsMessage(m.Raw) || m.Decode() != nil {
			continue
		}
		switch m.Type {
		case stun.BindingRequest:
			// Devices ask here for their external address too. The answer is about
			// as small as the question, and a limit keeps strangers from using it.
			if now := time.Now(); now.Sub(window) > time.Second {
				window, answered = now, 0
			}
			if answered++; answered > 50 {
				continue
			}
			r, err := stun.Build(stun.NewTransactionIDSetter(m.TransactionID), stun.BindingSuccess,
				&stun.XORMappedAddress{IP: src.Addr().AsSlice(), Port: int(src.Port())})
			if err == nil {
				_, _ = h.conn.WriteToUDPAddrPort(r.Raw, src)
			}
		case stun.BindingSuccess:
			var x stun.XORMappedAddress
			if x.GetFrom(m) != nil {
				continue
			}
			ip, _ := netip.AddrFromSlice(x.IP)
			h.mu.Lock()
			ch := h.wait[m.TransactionID]
			h.mu.Unlock()
			select {
			case ch <- netip.AddrPortFrom(ip.Unmap(), uint16(x.Port)):
			default:
			}
		}
	}
}

// ask sends one request to all servers and returns the first answer. Several
// servers are used to search the port range after the ports were lost.
func (h *helper) ask(ctx context.Context, servers ...netip.AddrPort) (netip.AddrPort, error) {
	m := must(stun.Build(stun.TransactionID, stun.BindingRequest))
	ch := make(chan netip.AddrPort, 1)
	h.mu.Lock()
	h.wait[m.TransactionID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.wait, m.TransactionID)
		h.mu.Unlock()
	}()
	for {
		for _, s := range servers {
			_, _ = h.conn.WriteToUDPAddrPort(m.Raw, s)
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

// holdPort keeps the tunnel port's mapping open and reports every change.
// last is the last known external address, or invalid on the very first start.
// lo to hi is the port block the provider gives this home. Ports outside it can
// belong to other customers and are never searched.
func holdPort(discover func(context.Context, netip.AddrPort) (netip.AddrPort, error), last netip.AddrPort, lo, hi uint16, changed func(netip.AddrPort, string)) (reflector func() netip.AddrPort) {
	a, b := newHelper(), newHelper()
	go keepPorts(a, b, discover, last, lo, hi, changed)
	return a.external
}

func keepPorts(a, b *helper, discover func(context.Context, netip.AddrPort) (netip.AddrPort, error), last netip.AddrPort, lo, hi uint16, changed func(netip.AddrPort, string)) {
	how := "own ports"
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
		for _, h := range []*helper{a, b} {
			e, err := within(6*time.Second, func(c context.Context) (netip.AddrPort, error) {
				ips, err := net.DefaultResolver.LookupNetIP(c, "ip4", "stun.cloudflare.com")
				if err != nil {
					return netip.AddrPort{}, err
				}
				return h.ask(c, netip.AddrPortFrom(ips[0].Unmap(), 3478))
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
		if ready {
			ea, errA := within(4*time.Second, func(c context.Context) (netip.AddrPort, error) { return a.ask(c, b.external()) })
			eb, errB := within(4*time.Second, func(c context.Context) (netip.AddrPort, error) { return b.ask(c, a.external()) })
			e, errT := within(4*time.Second, func(c context.Context) (netip.AddrPort, error) { return discover(c, a.external()) })
			if errA != nil || errB != nil || errT != nil {
				log.Printf("check failed (helpers %v %v, tunnel %v), learning again", errA, errB, errT)
				ready = false
				continue
			}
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
