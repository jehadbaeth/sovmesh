//go:build !linux

package udp

import (
	"errors"
	"net/netip"
)

const CanChooseInterface = false

func (b *Bind) SendVia(netip.AddrPort, []byte, int) error { return errors.ErrUnsupported }
