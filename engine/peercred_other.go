//go:build !linux

package engine

import "net"

// mayChange refuses everything until this system has its own check.
func mayChange(net.Conn) bool { return false }
