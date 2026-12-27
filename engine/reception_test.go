package engine

import (
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testInvitation() string {
	return code{id: 7, addrs: []netip.AddrPort{netip.MustParseAddrPort("192.0.2.1:41900")}}.String()
}

// testReception makes a reception whose code leads to this computer. Codes may only
// hold addresses of a home network, so the test needs one.
func testReception(t *testing.T) *Reception {
	t.Helper()
	var own []netip.Addr
	all, _ := net.InterfaceAddrs()
	for _, a := range all {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			own = append(own, p.Addr().Unmap())
		}
	}
	r, err := NewReception(own)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(r.Close)
	return r
}

func TestReception(t *testing.T) {
	r, want := testReception(t), testInvitation()
	if !LooksLikeReception(r.Text()) || LooksLikeCode(r.Text()) || LooksLikeReception(want) {
		t.Fatal("the two kinds of code are not told apart")
	}
	_, to, _ := parseReception(r.Text())

	// Rubbish and silence must not end it.
	for _, s := range []string{"", "\x00", "\xff\xff", "\x00\x05hello", "GET / HTTP/1.1\r\n\r\n"} {
		c, err := net.Dial("tcp4", to[0].String())
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte(s))
		if s == "" || s == "\x00" {
			defer c.Close() // stays open and says nothing more
		} else {
			c.Close()
		}
	}
	// The right address with another key: the television must not take it.
	other := testReception(t)
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(other.Text(), receptionPrefix))
	mixed := binary.BigEndian.AppendUint16(raw[:32:32], to[0].Port())
	mixed = append(mixed, to[0].Addr().AsSlice()...)
	if err := HandOver(receptionPrefix+base64.RawURLEncoding.EncodeToString(mixed), want, nil); err == nil {
		t.Fatal("handed over to a television that did not show the code")
	}
	if err := HandOver(r.Text(), "mesh1-nonsense", nil); err == nil {
		t.Fatal("handed over nonsense")
	}
	var prepared atomic.Bool
	if err := HandOver(r.Text(), want, func(uintptr) error { prepared.Store(true); return nil }); err != nil || !prepared.Load() {
		t.Fatal(err, prepared.Load())
	}
	if got, err := r.Wait(); err != nil || got != want {
		t.Fatal(got, err)
	}
	if err := HandOver(r.Text(), want, nil); err == nil {
		t.Fatal("the code worked twice")
	}
}

// Somebody else at the address of the television must not pass for it.
func TestReceptionImpostor(t *testing.T) {
	r := testReception(t)
	_, to, _ := parseReception(r.Text())
	l, err := net.Listen("tcp4", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		b := make([]byte, 18)
		_, _ = io.ReadFull(c, b)
		_, _ = c.Write(b[2:])
		c.Close()
	}()
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(r.Text(), receptionPrefix))
	b := binary.BigEndian.AppendUint16(raw[:32:32], uint16(l.Addr().(*net.TCPAddr).Port))
	b = append(b, to[0].Addr().AsSlice()...)
	if HandOver(receptionPrefix+base64.RawURLEncoding.EncodeToString(b), testInvitation(), nil) == nil {
		t.Fatal("believed the impostor")
	}
}

func TestReceptionStops(t *testing.T) {
	r := testReception(t)
	time.AfterFunc(20*time.Millisecond, r.Close)
	if _, err := r.Wait(); err == nil {
		t.Fatal("no error")
	}
	for _, s := range []string{"8.8.8.8", "127.0.0.1", "169.254.1.1", "fd00::1"} {
		if _, err := NewReception([]netip.Addr{netip.MustParseAddr(s)}); err == nil {
			t.Error("shows", s)
		}
	}
}

func FuzzReception(f *testing.F) {
	f.Add("meshtv1-" + strings.Repeat("A", 51))
	f.Fuzz(func(t *testing.T, s string) {
		_, to, err := parseReception(s)
		if err == nil && len(to) == 0 {
			t.Fatal("no address and no error")
		}
	})
}
