package engine

import (
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"os"
)

func (n *node) secretNow() secret { n.mu.Lock(); defer n.mu.Unlock(); return n.q.using }

func (h *hub) secretOf(id byte) secret {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.members[id].secrets.Now
}

func safe(n *node, h *hub) bool {
	n.mu.Lock()
	since := n.q.since
	n.mu.Unlock()
	return !n.secretNow().none() && n.secretNow() == h.secretOf(n.id) && protected(n.handshakes(), n.st.HubKey, since)
}

func TestQuantumEverywhere(t *testing.T) {
	t.Parallel()
	a, b, h := startMeshHub(t, loopback, loopback, nil)
	waitFor(t, "both agree with the hub", 20*time.Second, func() bool { return safe(a, h) && safe(b, h) })
	waitFor(t, "a direct path with a secret", 40*time.Second, func() bool {
		if !a.isDirect(b) || !b.isDirect(a) {
			return false
		}
		a.mu.Lock()
		p := a.peers[b.id]
		since := p.secretAt
		a.mu.Unlock()
		if protected(a.handshakes(), p.info.Key, since) {
			return true
		}
		a.handshakeWith(p.info.Key, false) // otherwise only after two minutes
		return false
	})
	if a.secretNow() == b.secretNow() {
		t.Fatal("the same secret for two devices")
	}
	if _, err := a.get(b, "/hello"); err != nil {
		t.Fatal(err)
	}
}

// Whatever step gets lost, the device finds the hub again.
func TestQuantumDisagreement(t *testing.T) {
	t.Parallel()
	for name, f := range map[string]func(a *node, h *hub){
		"the last answer got lost": func(a *node, h *hub) { // the hub is one step ahead
			x := newSecret()
			_ = a.keepSecrets(secretStore{Now: a.q.using, Next: x})
			h.members[a.id].secrets = secretStore{Now: x}
			_ = h.st.setSecret(h.members[a.id].Key, x)
		},
		"the hub has forgotten": func(a *node, h *hub) {
			h.members[a.id].secrets = secretStore{}
			_ = h.st.setSecret(h.members[a.id].Key, secret{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, _, h := startMeshHub(t, loopback, loopback, nil)
			waitFor(t, "agreement", 20*time.Second, func() bool { return safe(a, h) })
			a.mu.Lock()
			h.mu.Lock()
			f(a, h)
			want := h.members[a.id].secrets.Now
			a.synced = time.Time{} // the old session is over on both sides
			h.mu.Unlock()
			a.mu.Unlock()
			a.handshakeWith(a.st.HubKey, true)
			waitFor(t, "the secret of the hub", 25*time.Second, func() bool { return a.secretNow() == want })
			waitFor(t, "the hub", 15*time.Second, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.hubOK() })
		})
	}
}

func TestSecretSurvivesRestart(t *testing.T) {
	t.Parallel()
	hd, dd := newDaemon(t), newDaemon(t)
	if err := hd.becomeHub(InitRequest{Port: freePort()}); err != nil {
		t.Fatal(err)
	}
	h := hd.hub
	h.mu.Lock()
	h.addrs = loopbackOf(loopback(uint16(hd.conf.Port)))
	h.mu.Unlock()
	c, err := hd.add("a")
	if err != nil {
		t.Fatal(err)
	}
	if err := dd.join(c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "agreement", 20*time.Second, func() bool { return safe(dd.node, h) })
	first := dd.node.secretNow()
	if i, err := os.Stat(filepath.Join(dd.dir, secretsFile)); err != nil || runtime.GOOS != "windows" && i.Mode().Perm() != 0o600 { // there the folder protects it
		t.Fatal(i, err)
	}
	dd.node.stop()
	h.st.stop()
	hd2, dd2 := &daemon{dir: hd.dir, quit: func() {}}, &daemon{dir: dd.dir, quit: func() {}}
	if err := hd2.resume(); err != nil {
		t.Fatal(err)
	}
	defer hd2.hub.st.stop()
	if hd2.hub.secretOf(2) != first {
		t.Fatal("the hub has lost the secret")
	}
	if err := dd2.resume(); err != nil {
		t.Fatal(err)
	}
	defer dd2.node.stop()
	if dd2.node.secretNow() != first {
		t.Fatal("the device has lost the secret")
	}
	waitFor(t, "a protected session right away", 12*time.Second, func() bool { return dd2.status().Hub.Quantum })
	st := dd2.status()
	if age := time.Now().Unix() - st.Hub.Handshake; age < 0 || age > 60 || st.Hub.Key != dd2.node.st.HubKey || st.Key != publicKey(dd2.node.key) || st.Key == st.Hub.Key {
		t.Fatalf("handshake %d s ago, keys %q and %q", age, st.Key, st.Hub.Key)
	}
	waitFor(t, "a fresh secret after the restart", 20*time.Second, func() bool { return safe(dd2.node, hd2.hub) && dd2.node.secretNow() != first })
}

func TestSealedForOnePair(t *testing.T) {
	a, b, p := newSecret(), newSecret(), newSecret()
	x := a.seal(p, 3)
	if got, err := a.unseal(x, 3); err != nil || got != p {
		t.Fatal(got, err)
	}
	if _, err := a.unseal(x, 4); err == nil {
		t.Fatal("used for another device")
	}
	if _, err := b.unseal(x, 3); err == nil {
		t.Fatal("opened by another device")
	}
}
