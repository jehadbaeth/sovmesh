package udp

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

func open(t *testing.T) (*Bind, []conn.ReceiveFunc, uint16) {
	t.Helper()
	b := New(nil)
	fns, port, err := b.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, fns, port
}

func read(t *testing.T, f conn.ReceiveFunc) (string, conn.Endpoint) {
	t.Helper()
	bufs, sizes, eps := [][]byte{make([]byte, 2000)}, []int{0}, []conn.Endpoint{nil}
	if _, err := f(bufs, sizes, eps); err != nil {
		t.Fatal(err)
	}
	return string(bufs[0][:sizes[0]]), eps[0]
}

func TestSendAndReceive(t *testing.T) {
	a, _, pa := open(t)
	_, fns, pb := open(t)
	for i, ip := range []string{"127.0.0.1", "::1"} {
		if i >= len(fns) {
			t.Skip("no IPv6 here")
		}
		to := netip.AddrPortFrom(netip.MustParseAddr(ip), pb)
		if err := a.Send([][]byte{[]byte("one")}, &conn.StdNetEndpoint{AddrPort: to}); err != nil {
			t.Fatal(err)
		}
		got, from := read(t, fns[i])
		if got != "one" || from.DstToString() != netip.AddrPortFrom(to.Addr(), pa).String() {
			t.Error(got, from.DstToString())
		}
		if err := a.SendToTTL(to, []byte("low"), 3); err != nil {
			t.Error("low TTL:", err)
		} else if got, _ := read(t, fns[i]); got != "low" {
			t.Error(got)
		}
	}
	if _, _, err := a.Open(0); err == nil {
		t.Error("opened twice")
	}
	a.Close()
	if err := a.SendTo(netip.MustParseAddrPort("127.0.0.1:9"), nil); err == nil {
		t.Error("sent after closing")
	}
}

func TestDiscover(t *testing.T) {
	a, fns, port := open(t)
	go func() {
		for {
			if _, err := fns[0]([][]byte{make([]byte, 2000)}, []int{0}, []conn.Endpoint{nil}); err != nil {
				return
			}
		}
	}()
	s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	go func() { // loses the first question, then answers with an unknown attribute in front
		buf := make([]byte, 100)
		for i := 0; ; i++ {
			_, from, err := s.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			if i == 0 {
				continue
			}
			r := append([]byte{1, 1, 0, 20}, buf[4:20]...)
			r = append(r, 0x80, 0x22, 0, 3, 'a', 'b', 'c', 0, 0, 0x20, 0, 8, 0, 1)
			r = binary.BigEndian.AppendUint16(r, from.Port()^0x2112)
			ip := from.Addr().Unmap().As4()
			r = binary.BigEndian.AppendUint32(r, binary.BigEndian.Uint32(ip[:])^stunCookie)
			_, _ = s.WriteToUDPAddrPort(r, from)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := a.Discover(ctx, s.LocalAddr().(*net.UDPAddr).AddrPort())
	if err != nil || got.Port() != port || got.Addr().String() != "127.0.0.1" {
		t.Fatal(got, err)
	}
}

func TestQuestionAndAnswer(t *testing.T) {
	for _, a := range []string{"198.51.100.7:42100", "[2001:db8::7]:51900"} {
		q, id := Question()
		if got, _, question, ok := Read(q); !ok || !question || got != id {
			t.Fatal("question not understood")
		}
		got, seen, question, ok := Read(Answer(id, netip.MustParseAddrPort(a)))
		if !ok || question || got != id || seen.String() != a {
			t.Fatal(a, seen)
		}
	}
}

func FuzzAnswer(f *testing.F) {
	f.Add(append([]byte{1, 1, 0, 12, 0x21, 0x12, 0xA4, 0x42}, make([]byte, 24)...))
	b := New(nil)
	f.Fuzz(func(_ *testing.T, p []byte) { b.answer(p); Read(p) })
}
