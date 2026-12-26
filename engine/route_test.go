package engine

import (
	"os"
	"testing"

	"golang.zx2c4.com/wireguard/tun"
)

type sink struct {
	tun.Device
	got int
}

func (s *sink) Read([][]byte, []int, int) (int, error) { return 0, os.ErrClosed }
func (s *sink) Write(b [][]byte, _ int) (int, error)   { s.got++; return len(b), nil }

// The system may forward packets. A device must reach this machine's mesh
// address only, never the home network, containers or the internet behind it.
func TestOnlyOwnAddressReachesTheSystem(t *testing.T) {
	for _, c := range []struct {
		src, dst [4]byte
		app, ctl int
	}{
		{[4]byte{10, 77, 0, 3}, [4]byte{10, 77, 0, 2}, 1, 0},
		{[4]byte{10, 78, 0, 3}, [4]byte{10, 76, 0, 2}, 1, 0},
		{[4]byte{10, 79, 0, 1}, [4]byte{10, 79, 0, 2}, 0, 1},
		{[4]byte{10, 77, 0, 3}, [4]byte{192, 168, 0, 14}, 0, 0},
		{[4]byte{10, 77, 0, 3}, [4]byte{172, 17, 0, 2}, 0, 0},
		{[4]byte{10, 77, 0, 3}, [4]byte{127, 0, 0, 1}, 0, 0},
		{[4]byte{10, 77, 0, 3}, [4]byte{1, 1, 1, 1}, 0, 0},
		{[4]byte{10, 77, 0, 3}, [4]byte{224, 0, 0, 251}, 0, 0},
		{[4]byte{10, 77, 0, 3}, [4]byte{10, 77, 0, 255}, 0, 0},
		{[4]byte{10, 77, 0, 3}, [4]byte{10, 77, 0, 4}, 0, 0},
		{[4]byte{10, 79, 0, 3}, [4]byte{10, 77, 0, 2}, 0, 0},
		{[4]byte{192, 168, 0, 9}, [4]byte{10, 77, 0, 2}, 0, 0},
	} {
		app, ctl := &sink{}, &sink{}
		r := newRouter(app, ctl, nil, 2)
		p := make([]byte, 16+40)
		p[16], p[25] = 0x45, 17
		copy(p[28:], c.src[:])
		copy(p[32:], c.dst[:])
		if _, err := r.Write([][]byte{p}, 16); err != nil {
			t.Fatal(err)
		}
		if app.got != c.app || ctl.got != c.ctl {
			t.Errorf("%v to %v: system %d, own %d", c.src, c.dst, app.got, ctl.got)
		}
	}
}
