//go:build !linux

package engine

import "net"

// callerID refuses everything until this system has its own check.
func callerID(net.Conn) (uint32, bool) { return 0, false }
