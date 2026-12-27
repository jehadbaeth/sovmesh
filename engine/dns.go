package engine

import (
	"context"
	"encoding/binary"
	"io"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// Android sends every DNS question of the phone to the server of the VPN, and
// Windows does so while the internet goes through home. So
// this small server answers the names of our devices, and hands everything else
// unchanged to the servers that the phone would have asked.

// NameServer is where a phone has to send its DNS questions.
var NameServer = netip.AddrFrom4([4]byte{10, netCtl, 1, 1})

const dnsMax = 1232 // fits into one packet everywhere

type nameServer struct {
	tun     tun.Device
	net     *netstack.Net
	names   func() map[string]byte
	servers func() []netip.AddrPort
	prepare func(fd uintptr) error
	home    func() func(ctx context.Context, network, addr string) (net.Conn, error) // when all questions go to the hub
	good    atomic.Pointer[netip.AddrPort]                                           // the server that answered last
	free    chan struct{}                                                            // limits the questions under way
}

func newNameServer(names func() map[string]byte, sys System) (*nameServer, error) {
	t, n, err := builtInStack(NameServer)
	if err != nil {
		return nil, err
	}
	s := &nameServer{tun: t, net: n, names: names, servers: sys.DNS, prepare: sys.Prepare, free: make(chan struct{}, 100)}
	u, err := n.ListenUDP(&net.UDPAddr{Port: 53})
	if err != nil {
		return nil, err
	}
	l, err := n.ListenTCP(&net.TCPAddr{Port: 53})
	if err != nil {
		return nil, err
	}
	go s.serveUDP(u)
	go s.serveTCP(l)
	return s, nil
}

func (s *nameServer) serveUDP(c net.PacketConn) {
	buf := make([]byte, 4096)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		q := append([]byte(nil), buf[:n]...)
		select {
		case s.free <- struct{}{}:
		default:
			continue // the phone asks again
		}
		go func() {
			defer func() { <-s.free }()
			a := s.answer(q, false)
			if len(a) > dnsMax {
				a = cut(q)
			}
			if a != nil {
				_, _ = c.WriteTo(a, from)
			}
		}()
	}
}

func (s *nameServer) serveTCP(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			for {
				_ = c.SetDeadline(time.Now().Add(15 * time.Second))
				q, err := readTCP(c)
				if err != nil {
					return
				}
				a := s.answer(q, true)
				if a == nil || writeTCP(c, a) != nil {
					return
				}
			}
		}()
	}
}

func readTCP(c io.Reader) ([]byte, error) {
	var n [2]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint16(n[:]))
	_, err := io.ReadFull(c, b)
	return b, err
}

func writeTCP(c io.Writer, b []byte) error {
	_, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...))
	return err
}

func (s *nameServer) answer(q []byte, tcp bool) []byte { return s.answerWith(s.names, q, tcp) }

func (s *nameServer) answerWith(names func() map[string]byte, q []byte, tcp bool) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(q)
	if err != nil || h.Response {
		return nil
	}
	ask, err := p.Question()
	if err != nil {
		return reply(h, nil, dnsmessage.RCodeFormatError, nil)
	}
	name, ours := strings.CutSuffix(strings.ToLower(ask.Name.String()), nameSuffix+".")
	if ours {
		id, ok := names()[name]
		if !ok {
			return reply(h, &ask, dnsmessage.RCodeNameError, nil)
		}
		if ask.Type != dnsmessage.TypeA || ask.Class != dnsmessage.ClassINET {
			return reply(h, &ask, dnsmessage.RCodeSuccess, nil)
		}
		ip := MeshIP(id).As4()
		return reply(h, &ask, dnsmessage.RCodeSuccess, &ip)
	}
	if a := s.forward(q, tcp); a != nil {
		return a
	}
	return reply(h, &ask, dnsmessage.RCodeServerFailure, nil)
}

func reply(h dnsmessage.Header, q *dnsmessage.Question, code dnsmessage.RCode, ip *[4]byte) []byte {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true, RCode: code})
	if q != nil {
		_ = b.StartQuestions()
		_ = b.Question(*q)
		if ip != nil {
			_ = b.StartAnswers()
			_ = b.AResource(dnsmessage.ResourceHeader{Name: q.Name, Class: q.Class, TTL: 10}, dnsmessage.AResource{A: *ip})
		}
	}
	out, err := b.Finish()
	if err != nil {
		return nil
	}
	return out
}

// cut tells the phone to ask again over TCP.
func cut(q []byte) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(q)
	if err != nil {
		return nil
	}
	ask, err := p.Question()
	if err != nil {
		return nil
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, Truncated: true, RecursionDesired: h.RecursionDesired, RecursionAvailable: true})
	_ = b.StartQuestions()
	_ = b.Question(ask)
	out, _ := b.Finish()
	return out
}

// forward asks the first server, and after a moment the next one too. The first
// answer counts.
func (s *nameServer) forward(q []byte, tcp bool) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	servers := slices.Clone(s.servers())
	if s.home != nil && s.home() != nil {
		servers = []netip.AddrPort{netip.AddrPortFrom(homeDNS, 53)}
	}
	if g := s.good.Load(); g != nil { // do not wait for a silent one each time
		if i := slices.Index(servers, *g); i > 0 {
			servers[0], servers[i] = servers[i], servers[0]
		}
	}
	servers = servers[:min(len(servers), 4)]
	got := make(chan []byte, len(servers))
	left := len(servers)
	next := time.NewTimer(0)
	defer next.Stop()
	for i := 0; left > 0; {
		select {
		case <-next.C:
			if i < len(servers) {
				to := servers[i]
				go func() {
					a := s.ask(ctx, to, q, tcp)
					if a != nil {
						s.good.Store(&to)
					}
					got <- a
				}()
				i++
				next.Reset(800 * time.Millisecond)
			}
		case a := <-got:
			if a != nil {
				return a
			}
			left--
			next.Reset(0)
		case <-ctx.Done():
			return nil
		}
	}
	return nil
}

func (s *nameServer) ask(ctx context.Context, to netip.AddrPort, q []byte, tcp bool) []byte {
	d := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if s.prepare != nil {
			if e := raw.Control(func(fd uintptr) { err = s.prepare(fd) }); e != nil {
				return e
			}
		}
		return err
	}}
	network := "udp"
	if tcp {
		network = "tcp"
	}
	dial := d.DialContext
	if s.home != nil {
		if h := s.home(); h != nil {
			dial = h
		}
	}
	c, err := dial(ctx, network, to.String())
	if err != nil {
		return nil
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if tcp {
		if writeTCP(c, q) != nil {
			return nil
		}
		a, _ := readTCP(c)
		return a
	}
	if _, err := c.Write(q); err != nil {
		return nil
	}
	buf := make([]byte, 65535)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return nil
		}
		if n >= 12 && buf[0] == q[0] && buf[1] == q[1] && buf[2]&0x80 != 0 {
			return buf[:n]
		}
	}
}

// toPhone hands the packets of the name server to the system.
func (r *router) toPhone(from tun.Device) {
	const room = 16
	bufs, sizes := [][]byte{make([]byte, 65535)}, []int{0}
	for {
		if _, err := from.Read(bufs, sizes, room); err != nil {
			return
		}
		if _, err := r.Device.Write([][]byte{bufs[0][:room+sizes[0]]}, room); err != nil {
			log.Print("name server: ", err)
		}
	}
}
