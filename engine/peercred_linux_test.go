package engine

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestCallerID(t *testing.T) {
	l := must(net.Listen("unix", filepath.Join(t.TempDir(), "s")))
	defer l.Close()
	c := must(net.Dial("unix", l.Addr().String()))
	defer c.Close()
	who, ok := callerID(must(l.Accept()))
	if !ok || who.id != strconv.Itoa(os.Getuid()) || !who.root {
		t.Fatalf("%+v %v", who, ok)
	}
}
