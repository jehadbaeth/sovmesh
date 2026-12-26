package engine

import (
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

// Somebody switches the connection off while packets are on their way. With the
// device of wireguard-go this ended the program now and then.
func TestCloseWhileSending(t *testing.T) {
	for range 60 {
		d, n, err := builtInStack(netip.MustParseAddr("10.77.0.9"))
		if err != nil {
			t.Fatal(err)
		}
		c, err := n.DialUDPAddrPort(netip.AddrPort{}, netip.MustParseAddrPort("10.77.0.1:9"))
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				for i := 0; i < 5000; i++ {
					if _, err := c.Write([]byte("x")); err != nil {
						return
					}
				}
			}(c)
		}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			b, s := [][]byte{make([]byte, 2000)}, []int{0}
			for {
				if _, err := d.Read(b, s, 0); err != nil {
					return
				}
			}
		}()
		time.Sleep(2 * time.Millisecond)
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		_ = d.Close() // twice does no harm
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("the reader hangs")
		}
		wg.Wait()
	}
}
