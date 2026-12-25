package engine

import (
	"errors"
	"reflect"
	"unsafe"

	"golang.zx2c4.com/wireguard/tun/netstack"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

// noRACK turns off RACK loss recovery in the prototype's own TCP stack. With it
// a connection hardly moves for a long time after a burst of lost packets.
// wireguard-go does not give access to the stack, so this reaches into it. The
// final tool uses the kernel's TCP and does not need this.
func noRACK(n *netstack.Net) error {
	f := reflect.ValueOf(n).Elem().FieldByName("stack")
	if !f.IsValid() || f.Type() != reflect.TypeFor[*stack.Stack]() {
		return errors.New("netstack layout changed")
	}
	s := *(**stack.Stack)(unsafe.Pointer(f.UnsafeAddr()))
	o := tcpip.TCPRecovery(0)
	if err := s.SetTransportProtocolOption(tcp.ProtocolNumber, &o); err != nil {
		return errors.New(err.String())
	}
	return nil
}
