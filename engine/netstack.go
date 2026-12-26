package engine

import (
	"errors"
	"reflect"
	"unsafe"

	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

// stackOf reaches into wireguard-go, which does not give access to its stack.
func stackOf(n *netstack.Net) (*stack.Stack, error) {
	f := reflect.ValueOf(n).Elem().FieldByName("stack")
	if !f.IsValid() || f.Type() != reflect.TypeFor[*stack.Stack]() {
		return nil, errors.New("netstack layout changed")
	}
	return *(**stack.Stack)(unsafe.Pointer(f.UnsafeAddr())), nil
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
