package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// Everything the app on a phone does, except for showing it.
func TestPhoneCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a phone has no Windows, and there the internet through home is refused")
	}
	port := freePort()
	hd := newDaemon(t)
	if err := hd.becomeHub(InitRequest{Port: port}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hd.hub.st.stop)
	hd.hub.mu.Lock()
	hd.hub.addrs = func() []netip.AddrPort { return loopback(uint16(port)) }
	hd.hub.mu.Unlock()
	code, err := hd.add("phone")
	if err != nil {
		t.Fatal(err)
	}
	var opened atomic.Pointer[Routes]
	var reopen atomic.Int32
	dir := t.TempDir()
	sys := System{Addrs: loopback, Reopen: func() { reopen.Add(1) }, Open: func(id byte, r Routes) (tun.Device, error) {
		opened.Store(&r)
		d, _, err := builtInStack(MeshIP(id))
		return d, err
	}}
	c := NewClient(dir, sys)
	ask := func(method, path, body string) string {
		t.Helper()
		s, err := c.Ask(method, path, body, "")
		if err != nil {
			t.Fatal(path, err)
		}
		return s
	}
	if err := c.Join(code); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	waitFor(t, "connected", 10*time.Second, func() bool { return c.Status().HubOK })
	var s Status
	if err := json.Unmarshal([]byte(ask("GET", "/status", "")), &s); err != nil || !s.HubOK || !s.MayChange {
		t.Fatal(err, s)
	}
	if !strings.Contains(ask("GET", "/check", ""), "level") || !strings.Contains(ask("GET", "/ping?to=hub", ""), "ms") {
		t.Error("check or ping")
	}

	// Through home: only when it is offered, and with a new interface.
	if _, err := c.Ask("POST", "/use", "internet on", ""); err == nil {
		t.Error("used what is not offered")
	}
	if _, err := c.Ask("POST", "/add", "guest", "123456"); err == nil {
		t.Error("a phone without the right has added a device")
	}
	if err := hd.setShare("internet on"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "offered", 15*time.Second, func() bool { return c.Status().Offers.Internet })
	ask("POST", "/use", "internet on")
	waitFor(t, "asked for new routes", 5*time.Second, func() bool { return reopen.Load() == 1 })
	c.Stop()
	c = NewClient(dir, sys) // as after a restart of the app
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	if r := opened.Load(); !r.Internet {
		t.Error("the interface has no route for the internet")
	}
	waitFor(t, "connected again", 10*time.Second, func() bool { return c.Status().HubOK })
	time.Sleep(4 * time.Second)
	if reopen.Load() != 1 {
		t.Error("asks for new routes again and again")
	}

	// A file there and back.
	want := make([]byte, 3<<20+7)
	_, _ = rand.Read(want)
	name := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(name, want, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SendFile(context.Background(), Sending{To: "hub", Name: "photo.jpg", Size: int64(len(want)), MTime: 5}, f); err != nil {
		t.Fatal(err)
	}
	in := hd.files().list()
	if len(in) != 1 || in[0].State != "done" || in[0].Peer != "phone" {
		t.Fatal(in)
	}
	if got, _ := os.ReadFile(hd.files().path(in[0].ID)); !bytes.Equal(got, want) {
		t.Error("the file has changed on its way")
	}
	if f, err = os.Open(name); err != nil {
		t.Fatal(err)
	}
	if err := hd.send(context.Background(), Sending{To: "phone", Name: "photo.jpg", Size: int64(len(want)), MTime: 5}, 0, f); err == nil {
		t.Error("sent without asking first")
	}
	if _, err := hd.sendOffset(Sending{To: "phone", Name: "photo.jpg", Size: int64(len(want)), MTime: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := hd.send(context.Background(), Sending{To: "phone", Name: "photo.jpg", Size: int64(len(want)), MTime: 5}, 0, f); err != nil {
		t.Fatal(err)
	}
	var id string
	for _, x := range c.d.files().list() {
		if x.In {
			id = x.ID
		}
	}
	p, err := c.FilePath(id)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, want) {
		t.Error("the file has changed on its way to the phone")
	}
	ask("DELETE", "/files/"+id, "")
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("still there", err)
	}
	c.Stop()
	if err := c.Leave(); err != nil || c.d.set.Use.Internet {
		t.Error("leaving keeps the way through home", err)
	}
}
