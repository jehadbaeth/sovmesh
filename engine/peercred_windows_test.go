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
	// A real handle, as callerID has it. The one from GetCurrentProcessToken cannot be copied.
	var own windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &own); err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	if isAdmin(own) != own.IsElevated() {
		t.Errorf("administrator %v, elevated %v", isAdmin(own), own.IsElevated())
	}
}
