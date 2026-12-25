package engine

import (
	"net"
	"testing"
	"time"
)

// Switching off while our own connections are sending must not hang. The
// built-in stack holds a lock while it hands us a packet, and needs the same
// lock to close.
func TestStopWhileSending(t *testing.T) {
	k, _ := newKey(t)
	for i := range 30 {
		s, err := newStation(2, k, System{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		for port := range 40 {
			go func() {
				c, err := s.ctl.DialTCP(&net.TCPAddr{IP: ctlIP(HubID).AsSlice(), Port: 1000 + port})
				if err == nil {
					c.Close()
				}
			}()
		}
		time.Sleep(time.Duration(i%5) * 100 * time.Microsecond)
		done := make(chan struct{})
		go func() { s.stop(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d hangs", i)
		}
	}
}
