package engine

import (
	"net"
	"strconv"

	"golang.org/x/sys/unix"
)

const needsRoot = "this needs root, please use sudo"

// callerID is the user at the other end of the local socket.
func callerID(c net.Conn) (caller, bool) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return caller{}, false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return caller{}, false
	}
	var cred *unix.Xucred
	if e := raw.Control(func(fd uintptr) { cred, err = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED) }); e != nil || err != nil {
		return caller{}, false
	}
	return caller{id: strconv.FormatUint(uint64(cred.Uid), 10), root: cred.Uid == 0 || cred.Uid == uint32(unix.Getuid())}, true
}
