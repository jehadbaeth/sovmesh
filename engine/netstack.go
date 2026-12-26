package engine

import (
	"errors"
	"os"
	"reflect"
	"sync"
	"unsafe"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

// inside reaches into wireguard-go, which does not give access to its parts.
func inside[T any](n *netstack.Net, name string) (t T, err error) {
	f := reflect.ValueOf(n).Elem().FieldByName(name)
	if !f.IsValid() || f.Type() != reflect.TypeFor[T]() {
		return t, errors.New("netstack layout changed")
	}
	return *(*T)(unsafe.Pointer(f.UnsafeAddr())), nil
}

func stackOf(n *netstack.Net) (*stack.Stack, error) { return inside[*stack.Stack](n, "stack") }

// stackTun takes the packets out of a built-in stack. The one of wireguard-go
// closes its channel while a packet may still be on its way into it, and then the
// whole program ends.
type stackTun struct {
	tun.Device
	ep    *channel.Endpoint
	stack *stack.Stack
	out   chan *buffer.View // is never closed
	done  chan struct{}
	once  sync.Once
	event chan tun.Event
}

func newStackTun(d tun.Device, n *netstack.Net) (tun.Device, error) {
	s, e1 := stackOf(n)
	ep, e2 := inside[*channel.Endpoint](n, "ep")
	old, e3 := inside[*channel.NotificationHandle](n, "notifyHandle")
	if err := errors.Join(e1, e2, e3); err != nil {
		return nil, err
	}
	t := &stackTun{Device: d, ep: ep, stack: s, out: make(chan *buffer.View), done: make(chan struct{}), event: make(chan tun.Event, 1)}
	t.event <- tun.EventUp
	ep.RemoveNotify(old)
	ep.AddNotify(t)
	return t, nil
}

// WriteNotify waits until the packet is taken, so a fast sender is slowed down.
func (t *stackTun) WriteNotify() {
	pkt := t.ep.Read()
	if pkt == nil {
		return
	}
	v := pkt.ToView()
	pkt.DecRef()
	select {
	case t.out <- v:
	case <-t.done:
		v.Release()
	}
}

func (t *stackTun) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	select {
	case v := <-t.out:
		n, err := v.Read(bufs[0][offset:])
		v.Release()
		sizes[0] = n
		return 1, err
	case <-t.done:
		return 0, os.ErrClosed
	}
}

func (t *stackTun) Events() <-chan tun.Event { return t.event }

func (t *stackTun) Close() error {
	t.once.Do(func() {
		close(t.done) // first, so that nobody waits while holding a lock of the stack
		t.stack.RemoveNIC(1)
		t.stack.Close()
		t.ep.Close()
		close(t.event)
	})
	return nil
}

// noRACK turns off RACK loss recovery in our own TCP stack. With it a connection
// hardly moves for a long time after a burst of lost packets.
func noRACK(n *netstack.Net) error {
	s, err := stackOf(n)
	if err != nil {
		return err
	}
	o := tcpip.TCPRecovery(0)
	if err := s.SetTransportProtocolOption(tcp.ProtocolNumber, &o); err != nil {
		return errors.New(err.String())
	}
	return nil
}

// ownStack is the built-in stack for what the service itself does over the mesh
// address, such as files. It keeps to its own ports.
func ownStack(id byte) (tun.Device, *netstack.Net, error) {
	t, n, err := builtInStack(MeshIP(id))
	if err != nil {
		return nil, nil, err
	}
	s, err := stackOf(n)
	if err == nil {
		if e := s.SetPortRange(ownPort+1, ownPortTo); e != nil {
			err = errors.New(e.String())
		}
	}
	if err != nil {
		t.Close()
		return nil, nil, err
	}
	return t, n, nil
}
