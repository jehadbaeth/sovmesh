package engine

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"golang.zx2c4.com/wireguard/device"
)

// WireGuard agrees on its keys with Curve25519. A large quantum computer could
// break that later, also for traffic that somebody records today. WireGuard has
// a place for an additional secret, the preshared key, and mixes it into every
// handshake. We fill it with secrets from ML-KEM-768 (FIPS 203). An attacker has
// to break both.
//
// A device and the hub agree on a new secret every hour, inside the tunnel. The
// key pair of ML-KEM is thrown away each time. The hub gives every two devices a
// random secret for their direct path. It is sealed with a key that comes from
// ML-KEM too, so it is safe even in a session from before the first agreement.
//
// Changing a secret must never cut a device off. So it takes two steps, and both
// sides store the new secret before anybody uses it:
//
//	offer:  the device sends a public key, the hub answers with the ciphertext
//	commit: the hub changes over, and then the device
//
// When the last answer gets lost, the device does not know which secret the hub
// uses. WireGuard tells it: the hub's answer to a handshake is then invalid. The
// device tries its other secrets. This cannot be used to weaken a connection,
// because the hub answers with its own secret and no other.

type secret [32]byte

func (s secret) none() bool { return s == secret{} }

const (
	secretEvery = time.Hour
	secretRetry = 20 * time.Second
	// What a device can do, so that old and new versions work together.
	canQuantum  = "pq"
	secretsFile = "quantum.json"
)

// Secrets are written to a file of their own, readable only for the service.
type secretStore struct {
	Now  secret `json:"now"`
	Next secret `json:"next"`
}

func (s secret) MarshalText() ([]byte, error) {
	return []byte(base64.StdEncoding.EncodeToString(s[:])), nil
}

func (s *secret) UnmarshalText(b []byte) error {
	d, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil || len(d) != len(s) {
		return errors.New("bad secret")
	}
	copy(s[:], d)
	return nil
}

type offer struct {
	Key []byte `json:"key"` // ML-KEM-768 encapsulation key
}

type offerReply struct {
	Text  []byte `json:"text"` // ciphertext
	Proof []byte `json:"proof"`
}

// deriveSecret binds the shared secret to both devices and to this exchange.
func deriveSecret(shared, ek, ct []byte, hubKey, deviceKey string, old secret) (s secret) {
	h := sha256.New()
	for _, b := range [][]byte{ek, ct, []byte(hubKey), []byte(deviceKey)} {
		var n [4]byte
		n[0], n[1], n[2], n[3] = byte(len(b)>>24), byte(len(b)>>16), byte(len(b)>>8), byte(len(b))
		h.Write(n[:])
		h.Write(b)
	}
	copy(s[:], must(hkdf.Key(sha256.New, append(append([]byte(nil), shared...), old[:]...), h.Sum(nil), "sovmesh device secret 1", 32)))
	return
}

func (s secret) proof() []byte {
	m := hmac.New(sha256.New, must(hkdf.Key(sha256.New, s[:], nil, "sovmesh proof 1", 32)))
	m.Write([]byte("commit"))
	return m.Sum(nil)
}

func (s secret) box() cipher.AEAD {
	return must(cipher.NewGCMWithRandomNonce(must(aes.NewCipher(must(hkdf.Key(sha256.New, s[:], nil, "sovmesh pair 1", 32))))))
}

// seal hides the secret of a pair for one device. The number of the other device
// is part of it, so it cannot be used for another pair.
func (s secret) seal(pair secret, other byte) []byte {
	return s.box().Seal(nil, nil, pair[:], []byte{other})
}

func (s secret) unseal(b []byte, other byte) (p secret, err error) {
	d, err := s.box().Open(nil, nil, b, []byte{other})
	if err != nil || len(d) != len(p) {
		return p, errors.New("this secret is not for us")
	}
	copy(p[:], d)
	return p, nil
}

func newSecret() (s secret) { must(rand.Read(s[:])); return }

// setSecret tells WireGuard. Sessions that run are not disturbed.
func (s *station) setSecret(key string, x secret) error {
	k, err := keyHex(key)
	if err != nil {
		return err
	}
	return s.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\npreshared_key=%s\n", k, hex.EncodeToString(x[:])))
}

// handshakes tells when the session with each peer was made, by public key in hex.
func (s *station) handshakes() map[string]time.Time {
	out, key := map[string]time.Time{}, ""
	if s == nil { // a hub without a network, in tests
		return out
	}
	c, _ := s.dev.IpcGet()
	for _, l := range strings.Split(c, "\n") {
		if v, ok := strings.CutPrefix(l, "public_key="); ok {
			key = v
		} else if v, ok := strings.CutPrefix(l, "last_handshake_time_sec="); ok && v != "0" {
			var sec int64
			_, _ = fmt.Sscan(v, &sec)
			out[key] = time.Unix(sec, 0)
		} else if v, ok := strings.CutPrefix(l, "last_handshake_time_nsec="); ok && !out[key].IsZero() {
			var nsec int64
			_, _ = fmt.Sscan(v, &nsec)
			out[key] = out[key].Add(time.Duration(nsec))
		}
	}
	return out
}

// protected tells whether a session was made with a secret, which WireGuard has
// had since the given time.
func protected(all map[string]time.Time, key string, since time.Time) bool {
	k, err := keyHex(key)
	return err == nil && !since.IsZero() && all[k].After(since)
}

// handshakeAt gives the time of the last handshake with a peer in Unix seconds.
func handshakeAt(all map[string]time.Time, key string) int64 {
	k, err := keyHex(key)
	if t := all[k]; err == nil && !t.IsZero() {
		return t.Unix()
	}
	return 0
}

// --- the hub

// serveOffer is the first step for one device.
func (h *hub) serveOffer(w http.ResponseWriter, r *http.Request) {
	id, ok := asker(r)
	var q offer
	if !ok || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ek, err := mlkem.NewEncapsulationKey768(q.Key)
	if err != nil {
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.members[id]
	if m == nil {
		http.Error(w, "unknown device", http.StatusForbidden)
		return
	}
	if time.Since(m.offered) < time.Second { // each one is written to the disk
		http.Error(w, "too many offers", http.StatusTooManyRequests)
		return
	}
	m.offered = time.Now()
	shared, ct := ek.Encapsulate()
	next := m.secrets
	next.Next = deriveSecret(shared, q.Key, ct, publicKey(h.st.key), m.Key, m.secrets.Now)
	if err := h.keepSecrets(id, next); err != nil {
		http.Error(w, "the hub cannot store the secret", http.StatusInternalServerError)
		detail("quantum", "%s: storing failed: %v", m.Name, err)
		return
	}
	m.secrets = next
	detail("quantum", "%s has offered a new key", m.Name)
	_ = json.NewEncoder(w).Encode(offerReply{ct, next.Next.proof()})
}

func (h *hub) serveCommit(w http.ResponseWriter, r *http.Request) {
	id, ok := asker(r)
	proof, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64))
	if !ok || err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.members[id]
	switch {
	case m == nil:
		http.Error(w, "unknown device", http.StatusForbidden)
		return
	case !m.secrets.Now.none() && hmac.Equal(proof, m.secrets.Now.proof()): // asked again, the answer got lost
		return
	case m.secrets.Next.none() || !hmac.Equal(proof, m.secrets.Next.proof()):
		http.Error(w, "please make a new offer", http.StatusConflict)
		return
	}
	next := secretStore{Now: m.secrets.Next}
	if err := h.keepSecrets(id, next); err != nil {
		http.Error(w, "the hub cannot store the secret", http.StatusInternalServerError)
		return
	}
	if err := h.st.setSecret(m.Key, next.Now); err != nil {
		http.Error(w, "the hub cannot use the secret", http.StatusInternalServerError)
		detail("quantum", "%s: %v", m.Name, err)
		return
	}
	m.secrets = next
	if m.secretAt.IsZero() {
		m.secretAt = time.Now()
	}
	detail("quantum", "%s uses its new secret", m.Name)
}

// asker is the device that sent a request. WireGuard has checked the address.
func asker(r *http.Request) (byte, bool) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	a, err := netip.ParseAddr(host)
	if err != nil || !a.Is4() {
		return 0, false
	}
	id := a.As4()[3]
	return id, a == ctlIP(id)
}

// pairSecret returns the secret of a pair, sealed for the device that asks. It
// changes only while both are here to learn about it.
func (h *hub) pairSecret(p *pair, me, other *member, now time.Time) []byte {
	if me.secrets.Now.none() || other.secrets.Now.none() || !me.can(canQuantum) || !other.can(canQuantum) {
		return nil
	}
	if p.secret.none() || other.Online && now.Sub(p.secretAt) > secretEvery {
		p.secret, p.secretAt = newSecret(), now
		p.sealed = [2][]byte{}
		detail("quantum", "new secret for %s and %s", me.Name, other.Name)
	}
	// Sealing uses a random number, so the result is kept. Otherwise every
	// answer would look like news.
	side := 0
	if me.ID > other.ID {
		side = 1
	}
	if p.sealed[side] == nil || p.sealedFor[side] != me.secrets.Now {
		p.sealed[side], p.sealedFor[side] = me.secrets.Now.seal(p.secret, other.ID), me.secrets.Now
	}
	return p.sealed[side]
}

func (m *member) can(what string) bool { return slices.Contains(m.abilities, what) }

// --- a device

type quantum struct {
	file    string
	store   secretStore
	using   secret    // what WireGuard has now
	since   time.Time // when WireGuard got one for the first time
	agreed  time.Time // when the hub confirmed the newest one in this run
	try     int
	wrongAt time.Time
	greeted time.Time // when we last called the hub because it was silent
}

func (n *node) loadSecrets() {
	if n.q.file == "" {
		return
	}
	if b, err := os.ReadFile(n.q.file); err == nil {
		if err := json.Unmarshal(b, &n.q.store); err != nil {
			detail("quantum", "the stored secrets are damaged: %v", err)
		}
	}
	if n.q.using = n.q.store.Now; !n.q.using.none() {
		n.q.since = time.Now()
	}
}

func (n *node) keepSecrets(s secretStore) error {
	if n.q.file != "" {
		if err := writeFile(n.q.file, s); err != nil {
			return err
		}
	}
	n.q.store = s
	return nil
}

// wrongSecret runs when the hub's answer to a handshake was invalid.
func (n *node) wrongSecret() {
	n.mu.Lock()
	// The message does not tell who has sent it. It was the hub if we have just
	// called that one, and have heard nothing else from it since.
	called := n.q.greeted.After(time.UnixMilli(n.route.viaHub.Load())) && time.Since(n.q.greeted) < 3*time.Second
	if n.hubOK() && !called || time.Since(n.q.wrongAt) < 500*time.Millisecond {
		n.mu.Unlock()
		return
	}
	n.q.wrongAt, n.q.greeted = time.Now(), time.Now() // it is called again below
	all := []secret{n.q.store.Now, n.q.store.Next, {}}
	for range all { // the next one that is different
		n.q.try++
		if s := all[n.q.try%len(all)]; s != n.q.using {
			if n.q.using = s; s.none() {
				n.q.agreed = time.Time{} // agree on a new one at once
			}
			break
		}
	}
	use, nr := n.q.using, n.q.try%len(all)
	n.mu.Unlock()
	detail("quantum", "the hub uses another secret, trying %s", []string{"the current one", "the next one", "none"}[nr])
	if err := n.setSecret(n.st.HubKey, use); err != nil {
		detail("quantum", "%v", err)
	}
	time.Sleep(120 * time.Millisecond) // WireGuard ignores two calls within 50 ms
	n.handshakeWith(n.st.HubKey, true)
}

// handshakeWith makes a new session. WireGuard ignores this for 5 s after the
// last one, unless now is set, which ends the old session too.
func (n *node) handshakeWith(key string, now bool) {
	k, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return
	}
	if p := n.dev.LookupPeer(device.NoisePublicKey(k)); p != nil {
		if now {
			p.ExpireCurrentKeypairs()
		}
		_ = p.SendHandshakeInitiation(false)
	}
}

// quantumLoop agrees on a new secret from time to time.
func (n *node) quantumLoop() {
	wait := 100 * time.Millisecond
	for n.pause(wait) {
		wait = time.Second
		n.mu.Lock()
		due := n.hubOK() && n.hubCan(canQuantum) && time.Since(n.q.agreed) > n.secretEvery && !(n.idle() && !n.q.using.none())
		n.mu.Unlock()
		if !due {
			continue
		}
		if err := n.agree(); err != nil {
			detail("quantum", "no new secret: %v", err)
			wait = secretRetry
		}
	}
}

func (n *node) agree() error {
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return err
	}
	ek := dk.EncapsulationKey().Bytes()
	b, _ := json.Marshal(offer{ek})
	answer, err := n.askHub("/quantum/offer", b)
	if err != nil {
		return err
	}
	var r offerReply
	if err := json.Unmarshal(answer, &r); err != nil {
		return err
	}
	shared, err := dk.Decapsulate(r.Text)
	if err != nil {
		return err
	}
	n.mu.Lock()
	// The secret that works is the one the hub has mixed in.
	s := secretStore{Now: n.q.using, Next: deriveSecret(shared, ek, r.Text, n.st.HubKey, publicKey(n.key), n.q.using)}
	if !hmac.Equal(r.Proof, s.Next.proof()) {
		n.mu.Unlock()
		return errors.New("the hub has got another result")
	}
	err = n.keepSecrets(s)
	n.mu.Unlock()
	if err != nil {
		return err
	}
	for i := 0; ; i++ { // the hub does not mind to be asked twice
		if _, err = n.askHub("/quantum/commit", s.Next.proof()); err == nil {
			break
		}
		if i == 3 || !n.pause(time.Second) {
			return err // the next handshake finds out which one counts
		}
	}
	n.mu.Lock()
	if n.q.since.IsZero() {
		n.q.since = time.Now()
	}
	n.q.using, n.q.agreed, n.q.try = s.Next, time.Now(), 0
	err = n.keepSecrets(secretStore{Now: s.Next})
	n.mu.Unlock()
	if err := errors.Join(err, n.setSecret(n.st.HubKey, s.Next)); err != nil {
		return err
	}
	detail("quantum", "new secret with the hub")
	hk, _ := keyHex(n.st.HubKey)
	if n.pause(max(0, 5100*time.Millisecond-time.Since(n.handshakes()[hk]))) {
		n.handshakeWith(n.st.HubKey, false) // use it now, not in two minutes
	}
	return nil
}

func (n *node) askHub(path string, body []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+ctlIP(HubID).String()+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	res, err := n.hubClient(8 * time.Second).Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err == nil && res.StatusCode != http.StatusOK {
		err = hubSays{res.StatusCode, strings.TrimSpace(string(b))}
	}
	return b, err
}

// usePairSecret takes the secret for a direct path out of the hub's answer.
// Callers hold n.mu.
func (n *node) usePairSecret(p *peerPath, i peerInfo) {
	if bytes.Equal(p.sealed, i.Secret) {
		return
	}
	var s secret
	if len(i.Secret) > 0 {
		var err error
		if s, err = n.q.using.unseal(i.Secret, i.ID); err != nil {
			// Sealed with a secret that we have just replaced. The next answer fits.
			return
		}
	}
	if err := n.setSecret(i.Key, s); err != nil {
		detail("quantum", "%s: %v", i.Name, err)
		return
	}
	p.sealed = i.Secret
	if s.none() {
		p.secretAt = time.Time{}
	} else if p.secretAt.IsZero() {
		p.secretAt = time.Now()
	}
	detail("quantum", "%s: secret for the direct path, in use %v", i.Name, !s.none())
}

func (n *node) hubCan(what string) bool { return slices.Contains(n.hubAbilities, what) }

// hubSays is a refusal from the hub, in its own words.
type hubSays struct {
	code int
	text string
}

func (e hubSays) Error() string { return e.text }

// plain makes an error of askHub fit for a person.
func plain(err error) error {
	var h hubSays
	switch {
	case err == nil:
		return nil
	case !errors.As(err, &h):
		return errors.New("the computer at home does not answer, please try again")
	case h.code == http.StatusNotFound:
		return errors.New("the computer at home needs a newer version of sovmesh for this")
	}
	return err
}
