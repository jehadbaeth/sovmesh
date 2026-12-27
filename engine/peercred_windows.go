package engine

import (
	"net"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const needsRoot = "this needs administrator rights. Please open the terminal with “Run as administrator”"

const getPeerPID = 0x58000100 // SIO_AF_UNIX_GETPEERPID

// callerID is the user of the program at the other end of the local socket. It
// goes by a number that Windows gives out again, so it only counts connections.
// What somebody may do is decided by a ticket, see ticket_windows.go. Root means that it runs with administrator rights, which an administrator's
// programs normally do not, or as the user of the service itself.
func callerID(c net.Conn) (caller, bool) {
	now := time.Now()
	u, ok := c.(*net.UnixConn)
	if !ok {
		return caller{}, false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return caller{}, false
	}
	var pid, n uint32
	if e := raw.Control(func(fd uintptr) {
		err = windows.WSAIoctl(windows.Handle(fd), getPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), 4, &n, nil, 0)
	}); e != nil || err != nil {
		return caller{}, false
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return caller{}, false
	}
	defer windows.CloseHandle(p)
	// Windows gives out process numbers again. A program that has started after the
	// connection cannot be the one that has made it.
	var born, x windows.Filetime
	if windows.GetProcessTimes(p, &born, &x, &x, &x) != nil || born.Nanoseconds() > now.UnixNano() {
		return caller{}, false
	}
	var t windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &t); err != nil {
		return caller{}, false
	}
	defer t.Close()
	who, err := tokenCaller(t)
	return who, err == nil
}

func tokenCaller(t windows.Token) (caller, error) {
	who, err := t.GetTokenUser()
	if err != nil {
		return caller{}, err
	}
	own, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return caller{}, err
	}
	return caller{id: who.User.Sid.String(), root: who.User.Sid.Equals(own.User.Sid) || isAdmin(t)}, nil
}

// isAdmin: the group of administrators is in the token and not only as a promise.
func isAdmin(t windows.Token) bool {
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	var i windows.Token
	if err := windows.DuplicateTokenEx(t, windows.TOKEN_QUERY, nil, windows.SecurityIdentification, windows.TokenImpersonation, &i); err != nil {
		return false
	}
	defer i.Close()
	yes, err := i.IsMember(admins)
	return err == nil && yes
}
