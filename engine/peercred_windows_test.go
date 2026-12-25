package engine

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCallerID(t *testing.T) {
	dir := must(os.MkdirTemp("", "m")) // short, a socket path may have 108 letters
	defer os.RemoveAll(dir)
	l := must(net.Listen("unix", filepath.Join(dir, "s")))
	defer l.Close()
	c := must(net.Dial("unix", l.Addr().String()))
	defer c.Close()
	s := must(l.Accept())
	defer s.Close()
	who, ok := callerID(s)
	if me := must(windows.GetCurrentProcessToken().GetTokenUser()); !ok || who.id != me.User.Sid.String() || !who.root {
		t.Fatalf("%+v %v", who, ok)
	}
	if isAdmin(windows.GetCurrentProcessToken()) != windows.GetCurrentProcessToken().IsElevated() {
		t.Error("wrong idea of administrators")
	}
}
