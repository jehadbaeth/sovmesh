package engine

import "testing"

func TestManagers(t *testing.T) {
	d := newDaemon(t)
	if d.mayManage(4242) || !d.mayManage(0) {
		t.Fatal("wrong start")
	}
	if err := d.allow(4242, true); err != nil || !d.mayManage(4242) || d.mayManage(4243) {
		t.Fatal(err)
	}
	again := &daemon{dir: d.dir}
	if err := again.loadSettings(); err != nil || !again.mayManage(4242) {
		t.Fatal("forgotten after a restart", err)
	}
	if err := d.allow(4242, false); err != nil || d.mayManage(4242) {
		t.Fatal(err)
	}
}
