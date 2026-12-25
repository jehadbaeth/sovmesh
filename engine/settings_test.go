package engine

import (
	"os"
	"testing"
)

func TestManagers(t *testing.T) {
	d := newDaemon(t)
	if d.mayManage(caller{id: "4242"}) || !d.mayManage(caller{id: "0", root: true}) {
		t.Fatal("wrong start")
	}
	const sid = "S-1-5-21-1111-2222-3333-1001"
	for _, id := range []string{"4242", sid} {
		me := caller{id: id}
		if err := d.allow(id, true); err != nil || !d.mayManage(me) || d.mayManage(caller{id: id + "3"}) {
			t.Fatal(id, err)
		}
		again := &daemon{dir: d.dir}
		if err := again.loadSettings(); err != nil || !again.mayManage(me) {
			t.Fatal("forgotten after a restart", err)
		}
		if err := d.allow(id, false); err != nil || d.mayManage(me) {
			t.Fatal(id, err)
		}
	}
	for _, bad := range []string{"", "root", "-1", "S-1", "S-1-5-x"} {
		if d.allow(bad, true) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	// As version 0.6 wrote it.
	if err := os.WriteFile(d.file("settings.json"), []byte(`{"managers":[1000]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.loadSettings(); err != nil || !d.mayManage(caller{id: "1000"}) || d.mayManage(caller{}) {
		t.Fatal("old settings", err)
	}
}
