package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

func TestBookTurnsOver(t *testing.T) {
	var b logbook
	p := filepath.Join(t.TempDir(), bookName)
	if err := b.open(p); err != nil {
		t.Fatal(err)
	}
	line := []byte(strings.Repeat("x", 99999) + "\n")
	for range 260 {
		if _, err := b.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	b.file.Close()
	all, _ := filepath.Glob(p + "*")
	if len(all) != bookFiles+1 {
		t.Fatal(all)
	}
	for _, f := range all {
		if i, _ := os.Stat(f); i.Size() > bookSize+200000 {
			t.Fatal(f, i.Size())
		}
	}
	if got := bookFrom(filepath.Dir(p), 250000); len(got) != 200000 {
		t.Fatal("whole lines only", len(got))
	}
}

func TestMaskAll(t *testing.T) {
	in := "via 203.0.113.9:41900 and [2001:db8:1:2::5]:7 on 192.168.0.4, 10.77.0.1 at 10:44:24.123456 version 1.2.3"
	want := "via 203.0.x.x:41900 and [2001:db8:x]:7 on 192.168.0.4, 10.77.0.1 at 10:44:24.123456 version 1.2.3"
	if got := maskAll(in); got != want {
		t.Fatal(got)
	}
}

// Windows can need minutes to make the network interface. Until then the status
// has to say so.
func TestStatusDuringSlowStart(t *testing.T) {
	go1 := make(chan struct{})
	d := newDaemon(t)
	d.sys.Tun = func(id byte) (tun.Device, error) {
		<-go1
		s, _, err := builtInStack(MeshIP(id))
		return s, err
	}
	key, _ := newKey(t)
	_, hub := newKey(t)
	if err := d.saveKey(key); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- d.startNode(nodeState{ID: 5, HubKey: hub, HubAddrs: loopback(9)}) }()
	seen := make(chan Status, 1)
	go func() {
		for d.status().Role == "none" && !d.status().Starting {
			time.Sleep(time.Millisecond)
		}
		seen <- d.status()
	}()
	select {
	case s := <-seen:
		if !s.Starting || s.Role != "none" {
			t.Fatal(s)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the status waits for the interface")
	}
	if err := d.leave(); err == nil {
		t.Fatal("left while the network was being set up")
	}
	close(go1)
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	defer d.node.stop()
	if s := d.status(); s.Starting || s.Role != "device" {
		t.Fatal(s)
	}
}
