package engine

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// mayChange tells whether the caller on the local socket is root, or the user
// the service itself runs as.
func mayChange(c net.Conn) bool {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	if e := raw.Control(func(fd uintptr) { cred, err = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); e != nil || err != nil {
		return false
	}
	return allowed(cred.Uid, uint32(os.Getuid()))
}

func allowed(caller, service uint32) bool { return caller == 0 || caller == service }
