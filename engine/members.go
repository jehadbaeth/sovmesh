package engine

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/curve25519"
)

const (
	codeFor    = 15 * time.Minute
	codePrefix = "mesh1-"
	maxAddrs   = 8
)

// Device is a device the hub knows. While Until is set, Key belongs to the
// one-time code and gives access to nothing but /join.
type Device struct {
	ID     byte      `json:"id"`
	Name   string    `json:"name"`
	Key    string    `json:"key"`
	Until  time.Time `json:"until,omitzero"`
	About  About     `json:"about,omitzero"`
	Admin  bool      `json:"admin,omitempty"` // may add, remove and rename devices, with the PIN
	Wrong  int       `json:"wrong,omitempty"` // PINs since the last right one
	Locked time.Time `json:"locked,omitzero"` // no PIN is accepted until then

	Limit   *limit      `json:"limit,omitempty"`  // nil: it may reach everything, see rules.go
	Ends    time.Time   `json:"ends,omitzero"`    // it is removed then
	Cards   []string    `json:"cards,omitempty"`  // hardware addresses, see wake.go
	Secrets secretStore `json:"secrets,omitzero"` // see quantum.go

	joinedKey string // the device has sent its own key, the change is on its way
}

var goodName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

func newHub(s *station) *hub {
	h := &hub{st: s, members: map[byte]*member{}, pairs: map[[2]byte]*pair{}, pending: map[byte]*Device{},
		reflector: func() netip.AddrPort { return netip.AddrPort{} }, joined: func(Device) error { return nil }, about: func(byte, About) {}, keepSecrets: func(byte, secretStore) error { return nil },
		keepCards: func(byte, []string) {}, look: make(chan struct{}, 1), reshare: make(chan struct{}, 1), me: aboutThis().clean()}
	h.seenAt = func(id byte) string {
		if m := h.members[id]; m != nil {
			k, _ := keyHex(m.Key)
			return s.endpoints()[k]
		}
		return ""
	}
	h.addrs = func() []netip.AddrPort { return localAddrs("", s.port()) }
	s.route.passing = h.passing
	return h
}

func (h *hub) listen() error {
	l, err := h.st.ctl.ListenTCP(&net.TCPAddr{Port: 80})
	if err != nil {
		return err
	}
	go func() { log.Print(controlServer(h.handler()).Serve(&fewEach{Listener: l, open: map[string]int{}})) }()
	return nil
}

// controlServer limits what one device, or somebody with an unused code, can
// take from the hub. A question may wait for a long time, see hold, so the time
// to read counts only until the question is here.
func controlServer(next http.Handler) *http.Server {
	return &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 8 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c := http.NewResponseController(w)
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
			_ = c.SetReadDeadline(time.Time{})
			if err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
			next.ServeHTTP(w, r)
		})}
}

// fewEach accepts only some connections at a time from one address.
type fewEach struct {
	net.Listener
	mu   sync.Mutex
	open map[string]int
}

const connsEach = 16

type countedConn struct {
	net.Conn
	once sync.Once
	end  func()
}

func (c *countedConn) Close() error {
	c.once.Do(c.end)
	return c.Conn.Close()
}

func (l *fewEach) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		from, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		l.mu.Lock()
		ok := l.open[from] < connsEach
		if ok {
			l.open[from]++
		}
		l.mu.Unlock()
		if !ok {
			c.Close()
			continue
		}
		return &countedConn{Conn: c, end: func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.open[from]--; l.open[from] <= 0 {
				delete(l.open, from)
			}
		}}, nil
	}
}

var goodWord = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// cleanWords keeps what looks like an ability, also a future one.
func cleanWords(in []string) (out []string) {
	for _, w := range in {
		if len(out) < 16 && goodWord.MatchString(w) {
			out = append(out, w)
		}
	}
	return
}

// taken tells whether a key belongs to the hub or to a device already.
// Callers hold h.mu.
func (h *hub) taken(key string) bool {
	if key == publicKey(h.st.key) {
		return true
	}
	for _, m := range h.members {
		if m.Key == key {
			return true
		}
	}
	for _, d := range h.pending {
		if d.Key == key || d.joinedKey == key {
			return true
		}
	}
	return false
}

// admit lets a device in. A device with a one-time code gets no mesh address.
func (h *hub) admit(d Device) error {
	k, err := keyHex(d.Key)
	if err != nil {
		return fmt.Errorf("device %q: %w", d.Name, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.ID <= HubID || d.ID > 254 || h.members[d.ID] != nil || h.pending[d.ID] != nil {
		return fmt.Errorf("device %q: number %d is not free", d.Name, d.ID)
	}
	if h.taken(d.Key) { // only a damaged file has this, and the others must still work
		log.Printf("device %s has the key of another one, leaving it out", d.Name)
		return nil
	}
	allowed := fmt.Sprintf("public_key=%s\nreplace_allowed_ips=true\nallowed_ip=%s/32\n", k, ctlIP(d.ID))
	if d.Until.IsZero() {
		allowed += fmt.Sprintf("allowed_ip=%s/32\n", MeshIP(d.ID))
	}
	if err := h.st.dev.IpcSet(allowed); err != nil {
		return err
	}
	if p, err := newProbeKey(h.st.key, d.Key); err == nil {
		h.st.bind.probeKeys.Store(d.ID, p)
	}
	if d.Until.IsZero() {
		m := &member{peerInfo: peerInfo{ID: d.ID, Name: d.Name, Key: d.Key, About: d.About}, admin: d.Admin, secrets: d.Secrets, limit: d.Limit, ends: d.Ends, cards: d.Cards}
		if !d.Secrets.Now.none() {
			if err := h.st.setSecret(d.Key, d.Secrets.Now); err != nil {
				return err
			}
			m.secretAt = time.Now()
		}
		h.members[d.ID] = m
		h.spread() // before the first packet can come
	} else {
		h.pending[d.ID] = &d
	}
	return nil
}

// expel cuts a device off. The others drop it at their next question to the hub.
func (h *hub) expel(id byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expelLocked(id)
}

func (h *hub) expelLocked(id byte) {
	for _, key := range []string{h.members[id].key(), h.pending[id].key()} {
		if k, err := keyHex(key); err == nil {
			_ = h.st.dev.IpcSet("public_key=" + k + "\nremove=true\n")
		}
	}
	h.st.bind.probeKeys.Delete(id)
	delete(h.members, id)
	delete(h.pending, id)
	for _, m := range h.members {
		if m.limit != nil { // numbers are given out again one day
			one := []Device{{Limit: m.limit}}
			forget(one, id)
			m.limit = one[0].Limit
		}
	}
	h.spread()
	for k := range h.pairs {
		if k[0] == id || k[1] == id {
			delete(h.pairs, k)
		}
	}
}

func (m *member) key() string {
	if m == nil {
		return ""
	}
	return m.Key
}

func (d *Device) key() string {
	if d == nil {
		return ""
	}
	return d.Key
}

// serveJoin takes the device's own key in exchange for the one-time code.
func (h *hub) serveJoin(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	a, err := netip.ParseAddr(host)
	var q struct {
		Key string `json:"key"`
	}
	if err != nil || !a.Is4() || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&q) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if _, err := keyHex(q.Key); err != nil {
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}
	id := a.As4()[3]
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.pending[id]
	if d == nil || time.Now().After(d.Until) || d.joinedKey != "" && d.joinedKey != q.Key {
		http.Error(w, "this code is used up or too old", http.StatusForbidden)
		return
	}
	if d.joinedKey == q.Key { // the answer got lost and the device asks again
		return
	}
	if h.taken(q.Key) {
		http.Error(w, "this key is in use already", http.StatusForbidden)
		return
	}
	now := Device{ID: id, Name: d.Name, Key: q.Key}
	if err := h.joined(now); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	d.joinedKey = q.Key
	// The answer still has to leave with the old key.
	time.AfterFunc(joinPause-time.Second, func() {
		h.mu.Lock()
		still := h.pending[id] == d
		if still {
			now.Limit, now.Ends = d.Limit, d.Ends
			h.expelLocked(id)
		}
		h.mu.Unlock()
		if still {
			if err := h.admit(now); err != nil {
				log.Print(err)
			}
			log.Printf("device %s has joined", now.Name)
		}
	})
}

const joinPause = 3 * time.Second

// code is what a new device needs to find the hub and prove that it was invited.
type code struct {
	id     byte
	hubKey [32]byte
	secret [16]byte
	addrs  []netip.AddrPort
}

func (c code) String() string {
	b := append([]byte{c.id}, c.hubKey[:]...)
	b = append(b, c.secret[:]...)
	for _, a := range c.addrs[:min(len(c.addrs), maxAddrs)] {
		ip := a.Addr().Unmap().AsSlice()
		b = append(b, byte(len(ip)))
		b = append(b, ip...)
		b = binary.BigEndian.AppendUint16(b, a.Port())
	}
	sum := sha256.Sum256(b)
	return codePrefix + base64.RawURLEncoding.EncodeToString(append(b, sum[:3]...))
}

// LooksLikeCode tells whether a text is a complete one-time code.
func LooksLikeCode(s string) bool {
	_, err := parseCode(s)
	return err == nil
}

func parseCode(s string) (c code, err error) {
	bad := errors.New("this is not a complete code, please copy it again")
	rest, ok := strings.CutPrefix(strings.Join(strings.Fields(s), ""), codePrefix)
	b, e := base64.RawURLEncoding.DecodeString(rest)
	if !ok || e != nil || len(b) < 52 {
		return c, bad
	}
	b, check := b[:len(b)-3], b[len(b)-3:]
	if sum := sha256.Sum256(b); !slices.Equal(sum[:3], check) {
		return c, bad
	}
	c.id = b[0]
	copy(c.hubKey[:], b[1:])
	copy(c.secret[:], b[33:])
	for b = b[49:]; len(b) > 0; {
		n := int(b[0])
		if n != 4 && n != 16 || len(b) < n+3 {
			return c, bad
		}
		ip, _ := netip.AddrFromSlice(b[1 : n+1])
		c.addrs = append(c.addrs, netip.AddrPortFrom(ip, binary.BigEndian.Uint16(b[n+1:])))
		b = b[n+3:]
	}
	if c.id <= HubID || c.id > 254 || len(c.addrs) == 0 {
		return c, bad
	}
	return c, nil
}

// key is the WireGuard key that belongs to the code.
func (c code) key() []byte {
	k := sha256.Sum256(append([]byte("mesh one-time code "), c.secret[:]...))
	clamp(k[:])
	return k[:]
}

func clamp(k []byte) { k[0], k[31] = k[0]&248, k[31]&127|64 }

func newPrivateKey() []byte {
	k := make([]byte, 32)
	must(rand.Read(k))
	clamp(k)
	return k
}

func publicKey(private []byte) string {
	return base64.StdEncoding.EncodeToString(must(curve25519.X25519(private, curve25519.Basepoint)))
}
