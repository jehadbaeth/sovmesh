package engine

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jehadbaeth/sovmesh/udp"
)

// A router that never lets the hub reach its own outer address must not make it
// ask the public server for ever.
func TestAsksThePublicServerRarely(t *testing.T) {
	srv := must(net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}))
	defer srv.Close()
	var asked atomic.Int32
	go func() {
		b := make([]byte, 1500)
		for {
			n, from, err := srv.ReadFromUDPAddrPort(b)
			if err != nil {
				return
			}
			if id, _, question, ok := udp.Read(b[:n]); ok && question {
				asked.Add(1)
				_, _ = srv.WriteToUDPAddrPort(udp.Answer(id, from), from)
			}
		}
	}()
	var held atomic.Int32
	never := func(context.Context, netip.AddrPort) (netip.AddrPort, error) {
		held.Add(1)
		return netip.AddrPort{}, errors.New("no answer")
	}
	holdPort(func() string { return srv.LocalAddr().String() }, never, netip.AddrPort{}, 0, 0, func(netip.AddrPort, string) { t.Error("nothing is known") })
	time.Sleep(3 * time.Second)
	if n := asked.Load(); n < 2 || n > 6 {
		t.Error("questions:", n)
	}
	if held.Load() < 3 {
		t.Error("the port is not kept open:", held.Load())
	}
	if askAgain(0) != 0 || askAgain(1) != 30*time.Second || askAgain(50) != 15*time.Minute {
		t.Error("waits")
	}
}
