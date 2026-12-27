//go:build !linux && !windows && !darwin

package engine

import "net"

const needsRoot = "this needs root, please use sudo"

// callerID refuses everything until this system has its own check.
func callerID(net.Conn) (caller, bool) { return caller{}, false }
