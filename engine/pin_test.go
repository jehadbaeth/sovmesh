package engine

import (
	"strings"
	"testing"
	"time"
)

func TestGoodPin(t *testing.T) {
	for p, ok := range map[string]bool{"": false, "12345": false, "123456": false, "654321": false, "000000": false, "24681a": false,
		"1234567890123": false, "135792": true, "123457": true, "112233": true, "408216": true} {
		if (goodPin(p) == nil) != ok {
			t.Errorf("%q: %v", p, goodPin(p))
		}
	}
}

func TestPinLock(t *testing.T) {
	t.Parallel()
	d := newDaemon(t)
	if err := d.becomeHub(InitRequest{Port: freePort(), Devices: []Device{{ID: 2, Name: "phone", Key: publicKey(newPrivateKey())}, {ID: 3, Name: "pc", Key: publicKey(newPrivateKey())}}}); err != nil {
		t.Fatal(err)
	}
	defer func() { d.hub.st.stop() }()
	says := func(id byte, pin, want string) {
		t.Helper()
		err := d.checkPin(id, pin)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("pin %q: %v, want %q", pin, err, want)
		}
	}
	says(2, "408216", "no PIN yet")
	if err := d.setPin("408216"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(must(d.read("hub.json"))), "408216") {
		t.Error("the PIN is stored readably")
	}
	says(2, "408216", "")
	says(2, "", "update sovmesh")
	for range 3 {
		says(2, "999111", "wrong PIN")
	}
	says(2, "408216", "") // forgives
	for range 4 {
		says(2, "999111", "wrong PIN")
	}
	says(2, "999111", "again in 15 minutes")
	says(2, "408216", "again in 15 minutes") // even the right one
	says(3, "408216", "")                    // others are not affected

	// A restart changes nothing.
	d.hub.st.stop()
	again := &daemon{dir: d.dir, sys: d.sys, quit: d.quit}
	if err := again.resume(); err != nil {
		t.Fatal(err)
	}
	d = again
	says(2, "408216", "again in")
	// After the pause one more round, then a longer pause.
	d.mu.Lock()
	d.conf.Devices[0].Locked = time.Now().Add(-time.Second)
	d.mu.Unlock()
	for range 4 {
		says(2, "999111", "wrong PIN")
	}
	says(2, "999111", "again in 30 minutes")
	if err := d.setAdmin("phone", true); err != nil { // the person at the hub helps
		t.Fatal(err)
	}
	says(2, "408216", "")
	if err := d.setPin(""); err != nil {
		t.Fatal(err)
	}
	says(2, "408216", "no PIN yet")
}

func TestStunChoice(t *testing.T) {
	for in, want := range map[string]string{"": "", "None": "none", "stun.example.org": "stun.example.org:3478", "a.b:99": "a.b:99"} {
		if got, err := cleanStun(in); got != want || err != nil {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"a b", "http://x", "x:0", "x:99999", "-a", ":3478", "a\nb"} {
		if got, err := cleanStun(bad); err == nil {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
	d := newDaemon(t)
	if err := d.becomeHub(InitRequest{Port: freePort(), Stun: "none"}); err != nil {
		t.Fatal(err)
	}
	defer d.hub.st.stop()
	if d.stun() != NoStun || d.status().Stun != NoStun {
		t.Error("asks although it should not")
	}
	if err := d.setStun(""); err != nil || d.stun() != DefaultStun {
		t.Error("the default does not come back:", err)
	}
}
