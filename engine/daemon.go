package engine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// daemon is the background service. It starts without a role and becomes the
// hub or a device on request. A command line, and later a GUI, talks to it over
// a local socket. Everybody may ask for the status, only root may change things.
type daemon struct {
	tickets *tickets // only on Windows
	dir     string
	sys     System
	quit    func() // ends the program, the service manager starts it again

	managing sync.Mutex // one change to the list of devices at a time, taken before all others
	pinning  sync.Mutex // one PIN at a time, taken before mu

	mu   sync.Mutex
	hub  *hub
	node *node
	conf hubConfig
	set  settings
	busy bool
	// starting is when the network was being set up. That can take minutes on
	// Windows, so it happens without the lock and everybody can see it.
	starting time.Time
	problem  string  // why that failed
	routes   *Routes // see System.routes
	box      *files  // use files()
	update   updater
}

type hubConfig struct {
	Name          string   `json:"name,omitempty"` // of the hub itself
	Port          int      `json:"port"`
	BlockFrom     int      `json:"block_from,omitempty"`
	BlockTo       int      `json:"block_to,omitempty"`
	LastID        byte     `json:"last_id"`        // numbers are not given out again soon
	Stun          string   `json:"stun,omitempty"` // empty: the default server
	ShareInternet bool     `json:"share_internet,omitempty"`
	ShareHome     bool     `json:"share_home,omitempty"`
	HideServices  bool     `json:"hide_services,omitempty"`
	Pin           *pinHash `json:"pin,omitempty"`
	Devices       []Device `json:"devices"`
}

func (d *daemon) file(name string) string { return filepath.Join(d.dir, name) }

func (d *daemon) read(name string) ([]byte, error) { return os.ReadFile(d.file(name)) }

func writeFile(path string, v any) error {
	b, ok := v.([]byte)
	if !ok {
		var err error
		if b, err = json.MarshalIndent(v, "", " "); err != nil {
			return err
		}
	}
	_ = os.Remove(path + ".new") // it could have the rights of somebody else
	f, err := os.OpenFile(path+".new", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func (d *daemon) loadKey() ([]byte, error) {
	b, err := os.ReadFile(d.file("key"))
	if err != nil {
		return nil, err
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != 32 {
		return nil, errors.New("the key file is damaged")
	}
	return k, nil
}

func (d *daemon) saveKey(k []byte) error {
	return writeFile(d.file("key"), []byte(base64.StdEncoding.EncodeToString(k)+"\n"))
}

// resume takes up the role from before the restart.
func (d *daemon) resume() error {
	d.mu.Lock()
	err := d.loadSettings()
	off := d.set.Off
	d.mu.Unlock()
	if err != nil {
		return fmt.Errorf("settings.json: %w", err)
	}
	if b, err := os.ReadFile(d.file("hub.json")); err == nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := json.Unmarshal(b, &d.conf); err != nil {
			return fmt.Errorf("hub.json: %w", err)
		}
		return d.startHub()
	}
	if b, err := os.ReadFile(d.file("node.json")); err == nil {
		var st nodeState
		if err := json.Unmarshal(b, &st); err != nil {
			return fmt.Errorf("node.json: %w", err)
		}
		if off {
			detail("start", "switched off by a person")
			return nil
		}
		return d.startNode(st)
	}
	return nil
}

func (d *daemon) startHub() error {
	k, err := d.loadKey()
	if err != nil {
		return err
	}
	s, err := newStation(HubID, k, d.sys, d.conf.Port)
	if err != nil {
		return err
	}
	h := newHub(s)
	h.keepSecrets, h.keepCards = d.keepSecrets, d.keepCards
	h.joined, h.about, h.me = d.deviceJoined, d.deviceAbout, d.about()
	h.name, h.manage, h.checkPin, h.pinSet = d.conf.Name, d.manageHere, d.checkPin, d.conf.Pin != nil
	for _, v := range d.conf.Devices {
		if !v.Until.IsZero() && time.Now().After(v.Until) || !v.Ends.IsZero() && time.Now().After(v.Ends) {
			continue
		}
		if err := h.admit(v); err != nil {
			return err
		}
	}
	holdHub(s, h, d.stun, d.file("external"), d.conf.Port, d.conf.BlockFrom, d.conf.BlockTo)
	// Last, because a joining device locks the hub first and then us.
	if err := h.listen(); err != nil {
		return err
	}
	d.hub = h
	go d.serveOwn(s, func(id byte) string { h.mu.Lock(); defer h.mu.Unlock(); return h.nameOf(id) })
	go d.expire()
	go h.gatewayLoop(func() (bool, bool) { d.mu.Lock(); defer d.mu.Unlock(); return d.conf.ShareInternet, d.conf.ShareHome })
	if d.sys.Tun != nil { // otherwise nobody else can reach a page here
		go h.pages.loop(s.done, MeshIP(HubID), false, d.showsPages, func() {})
	}
	go h.knockLoop()
	return nil
}

// stun runs in the background while the hub works.
func (d *daemon) stun() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return cmp.Or(d.conf.Stun, DefaultStun)
}

func (d *daemon) setStun(server string) error {
	server, err := cleanStun(server)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hub == nil {
		return errors.New("only the hub asks such a server")
	}
	c := d.conf
	c.Stun = server
	return d.save(c)
}

// startNode connects this device. Callers must not hold d.mu.
func (d *daemon) startNode(st nodeState) error {
	d.mu.Lock()
	if d.node != nil || !d.starting.IsZero() {
		d.mu.Unlock()
		return nil
	}
	d.starting, d.problem = time.Now(), ""
	d.mu.Unlock()
	defer took("start", "connecting this device")()
	k, err := d.loadKey()
	var n *node
	d.mu.Lock()
	sys := d.sys
	sys.use, sys.routes, d.routes = d.set.Use, d.routes, nil
	d.mu.Unlock()
	if err == nil {
		n, err = startNodeOn(sys, k, st, d.file("node.json"), "", nil)
	}
	if err != nil {
		log.Print("the network could not be set up: ", err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.starting = time.Time{}
	if err == nil {
		d.node = n
		go d.serveOwn(n.station, n.nameOf)
		if d.sys.Tun != nil && !d.sys.Saving {
			go n.pages.loop(n.done, MeshIP(n.id), true, d.showsPages, func() { poke(n.news) })
		}
	} else {
		d.problem = err.Error()
	}
	return err
}

// startSoon waits only a moment for a slow system, then it goes on by itself.
func (d *daemon) startSoon(st nodeState) error {
	ended := make(chan error, 1)
	go func() { ended <- d.startNode(st) }()
	select {
	case err := <-ended:
		return err
	case <-time.After(10 * time.Second):
		log.Print("setting up the network takes long, going on in the background")
		return nil
	}
}

// keepSecrets runs while the hub is locked.
func (d *daemon) keepSecrets(id byte, s secretStore) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Devices = slices.Clone(c.Devices)
	i := slices.IndexFunc(c.Devices, func(o Device) bool { return o.ID == id })
	if i < 0 {
		return errors.New("this device was removed")
	}
	c.Devices[i].Secrets = s
	return d.save(c)
}

// keepCards runs while the hub is locked.
func (d *daemon) keepCards(id byte, cards []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Devices = slices.Clone(c.Devices)
	if i := slices.IndexFunc(c.Devices, func(o Device) bool { return o.ID == id }); i >= 0 {
		c.Devices[i].Cards = cards
		_ = d.save(c)
	}
}

// deviceJoined runs while the hub is locked, so it only touches the file.
func (d *daemon) deviceJoined(v Device) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Devices = slices.Clone(c.Devices)
	i := slices.IndexFunc(c.Devices, func(o Device) bool { return o.ID == v.ID })
	if i < 0 {
		return errors.New("this device was removed")
	}
	v.Limit, v.Ends = c.Devices[i].Limit, c.Devices[i].Ends
	c.Devices[i] = v
	return d.save(c)
}

func (d *daemon) save(c hubConfig) error {
	if err := writeFile(d.file("hub.json"), c); err != nil {
		return err
	}
	d.conf = c
	return nil
}

func (d *daemon) expire() {
	for ; ; time.Sleep(20 * time.Second) {
		for _, v := range d.devices() {
			if !v.Until.IsZero() && time.Now().After(v.Until) || !v.Ends.IsZero() && time.Now().After(v.Ends) {
				log.Printf("the time of %s is over, removing it", v.Name)
				if _, err := d.manageHere("remove", v.Name); err != nil {
					log.Print(err)
				}
			}
		}
	}
}

func (d *daemon) devices() []Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.conf.Devices)
}

// claim makes sure that only one role is set up, and only once.
func (d *daemon) claim() (func(), error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, err := os.Stat(d.file("node.json")); err == nil || d.hub != nil || d.node != nil || d.busy {
		return nil, errors.New("this computer already belongs to a mesh, see mesh status")
	}
	d.busy = true
	return func() { d.mu.Lock(); d.busy = false; d.mu.Unlock() }, nil
}

type InitRequest struct {
	Port      int      `json:"port"`
	BlockFrom int      `json:"block_from"`
	BlockTo   int      `json:"block_to"`
	Key       string   `json:"key,omitempty"`      // keep the identity of an older hub
	External  string   `json:"external,omitempty"` // its last external address
	Stun      string   `json:"stun,omitempty"`     // server that tells the home's IPv4 address, or none
	Devices   []Device `json:"devices,omitempty"`
}

func (d *daemon) becomeHub(q InitRequest) error {
	done, err := d.claim()
	if err != nil {
		return err
	}
	defer done()
	if q.Port < 1 || q.Port > 65535 || q.BlockFrom < 0 || q.BlockTo > 65535 || q.BlockFrom > q.BlockTo {
		return errors.New("bad port")
	}
	if q.Stun, err = cleanStun(q.Stun); err != nil {
		return err
	}
	k := newPrivateKey()
	if q.Key != "" {
		if k, err = base64.StdEncoding.DecodeString(q.Key); err != nil || len(k) != 32 {
			return errors.New("bad key")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c := hubConfig{Port: q.Port, BlockFrom: q.BlockFrom, BlockTo: q.BlockTo, Stun: q.Stun, LastID: HubID, Devices: q.Devices}
	for _, v := range q.Devices {
		c.LastID = max(c.LastID, v.ID)
	}
	if q.External != "" {
		if err := writeFile(d.file("external"), []byte(q.External+"\n")); err != nil {
			return err
		}
	}
	if err := d.saveKey(k); err != nil {
		return err
	}
	d.conf = c
	if err := d.startHub(); err != nil {
		d.conf = hubConfig{}
		if strings.Contains(err.Error(), "forbidden by its access permissions") { // Windows keeps some ranges for itself
			return fmt.Errorf("Windows has reserved port %d, please choose another one, such as 41900", q.Port)
		}
		return err
	}
	return d.save(c)
}

func (d *daemon) add(name string) (string, error) {
	if !goodName.MatchString(name) || slices.Contains([]string{"all", "none", netInternet, netHome}, name) {
		return "", errors.New("a name has up to 31 small letters, digits and dashes")
	}
	// Asking again for a device that has not joined yet: a new code replaces the old one.
	// What the owner has allowed stays, or a guest could end up without its limit.
	var before Device
	if all := d.devices(); slices.ContainsFunc(all, func(v Device) bool { before = v; return v.Name == name && !v.Until.IsZero() }) {
		if err := d.remove(name); err != nil {
			return "", err
		}
	}
	d.mu.Lock()
	h, c := d.hub, d.conf
	d.mu.Unlock()
	if name == "hub" || name == c.Name || slices.ContainsFunc(c.Devices, func(v Device) bool { return v.Name == name }) {
		return "", fmt.Errorf("there is already a device called %s", name)
	}
	free := func(id byte) bool {
		return id > HubID && id < 255 && !slices.ContainsFunc(c.Devices, func(v Device) bool { return v.ID == id })
	}
	id := max(c.LastID, HubID)
	for range 256 {
		if id++; free(id) {
			break
		}
	}
	if !free(id) {
		return "", errors.New("the mesh is full")
	}
	k, err := d.loadKey()
	if err != nil {
		return "", err
	}
	n := code{id: id}
	copy(n.hubKey[:], must(base64.StdEncoding.DecodeString(publicKey(k))))
	if _, err := rand.Read(n.secret[:]); err != nil {
		return "", err
	}
	h.mu.Lock()
	n.addrs = h.addrs()
	h.mu.Unlock()
	v := Device{ID: id, Name: name, Key: publicKey(n.key()), Until: time.Now().Add(codeFor).Round(time.Second)}
	if before.Name == name {
		v.Limit, v.Ends = before.Limit, before.Ends
	}
	if err := h.admit(v); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c = d.conf
	c.LastID, c.Devices = id, append(slices.Clone(c.Devices), v)
	if err := d.save(c); err != nil {
		go h.expel(id)
		return "", err
	}
	return n.String(), nil
}

func (d *daemon) remove(name string) error {
	d.mu.Lock()
	h, c := d.hub, d.conf
	i := slices.IndexFunc(c.Devices, func(v Device) bool { return v.Name == name })
	if h == nil || i < 0 {
		d.mu.Unlock()
		return fmt.Errorf("there is no device called %s on this hub", name)
	}
	id := c.Devices[i].ID
	c.Devices = slices.Delete(slices.Clone(c.Devices), i, i+1)
	forget(c.Devices, id)
	err := d.save(c)
	if err != nil { // such as a full disk. It has to go anyway
		d.conf = c
		err = fmt.Errorf("%s is out now, but comes back when this computer starts again, because the list could not be stored: %w", name, err)
	}
	d.mu.Unlock()
	h.expel(id) // without our lock, the hub calls us with its own
	return err
}

func (d *daemon) join(text string) error {
	done, err := d.claim()
	if err != nil {
		return err
	}
	defer done()
	st, err := d.pair(text)
	if err != nil {
		return err
	}
	d.mu.Lock()
	if d.set.Off {
		s := d.set
		s.Off = false
		err = d.changeSettings(s)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	return d.startSoon(st)
}

// pair uses a one-time code and stores the result. The device makes its own key,
// which never leaves it.
func (d *daemon) pair(text string) (st nodeState, err error) {
	c, err := parseCode(text)
	if err != nil {
		return st, err
	}
	s, err := newStation(c.id, c.key(), System{Iface: d.sys.Iface, Prepare: d.sys.Prepare}, 0)
	if err != nil {
		return st, err
	}
	defer s.stop()
	detail("join", "as number %d, addresses of the hub: %v", c.id, c.addrs)
	hubKey := base64.StdEncoding.EncodeToString(c.hubKey[:])
	hk, _ := keyHex(hubKey)
	s.bind.set(HubID, &attempt{now: c.addrs})
	if err := s.dev.IpcSet(fmt.Sprintf("public_key=%s\nendpoint=%s\nallowed_ip=%s/32\npersistent_keepalive_interval=%d\n",
		hk, unknownEndpoint(HubID), ctlIP(HubID), keepalive)); err != nil {
		return st, err
	}
	own := newPrivateKey()
	body, _ := json.Marshal(map[string]string{"key": publicKey(own)})
	client := &http.Client{Timeout: 7 * time.Second, Transport: &http.Transport{DialContext: s.ctl.DialContext, DisableKeepAlives: true}}
	err = errors.New("no answer")
	for i := 0; i < 3 && err != nil; i++ {
		var res *http.Response
		if res, err = client.Post("http://"+ctlIP(HubID).String()+"/join", "application/json", bytes.NewReader(body)); err != nil {
			detail("join", "try %d: %v", i+1, err)
		} else {
			detail("join", "the hub answered: %s", res.Status)
			msg, _ := io.ReadAll(io.LimitReader(res.Body, 200))
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return st, errors.New(strings.TrimSpace(string(msg)))
			}
		}
	}
	if err != nil {
		return st, errors.New("the hub did not answer. The code may be used up or older than 15 minutes, or this network blocks the way to the hub")
	}
	s.stop()
	st = nodeState{ID: c.id, HubKey: hubKey, HubAddrs: c.addrs}
	d.mu.Lock()
	_ = os.Remove(d.file(secretsFile)) // of an earlier mesh
	err = errors.Join(d.saveKey(own), writeFile(d.file("node.json"), st))
	d.mu.Unlock()
	time.Sleep(joinPause) // the hub changes to the new key
	return st, err
}

func (d *daemon) leave() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy || !d.starting.IsZero() {
		return errors.New("busy, please try again")
	}
	s := d.set
	s.Use = Use{} // another mesh starts without it
	if err := d.changeSettings(s); err != nil {
		return err
	}
	for _, f := range []string{"hub.json", "node.json", "key", "external", secretsFile} {
		if err := os.Remove(d.file(f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	time.AfterFunc(300*time.Millisecond, d.quit)
	return nil
}

type callerKey struct{} // holds a caller

// TicketHeader tells on Windows who gives the command, see ticket_windows.go.
const TicketHeader = "Mesh-Ticket"

// known puts the caller of a ticket in the place of the one that the socket has told.
func (d *daemon) known(h http.Handler) http.Handler {
	if d.tickets == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, _ := d.tickets.take(r.Header.Get(TicketHeader))
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, who)))
	})
}

func (d *daemon) permitted(r *http.Request) bool {
	c, ok := r.Context().Value(callerKey{}).(caller)
	return ok && d.mayManage(c)
}

// commands is everything that a program on this device may ask.
func (d *daemon) commands() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		s := d.status()
		s.MayChange = d.permitted(r)
		_ = json.NewEncoder(w).Encode(s)
	})
	mux.HandleFunc("GET /log", func(w http.ResponseWriter, r *http.Request) {
		if !d.permitted(r) { // it tells who was where
			http.Error(w, needsRoot, http.StatusForbidden)
			return
		}
		if r.URL.Query().Has("all") {
			_, _ = w.Write(bookFrom(d.dir, 32<<20))
			return
		}
		n := 200
		_, _ = fmt.Sscan(r.URL.Query().Get("lines"), &n)
		fmt.Fprintln(w, book.tail(n))
	})
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		p, err := d.ping(r.URL.Query().Get("to"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		fmt.Fprint(w, pongJSON(p))
	})
	change := func(path string, f func(r *http.Request) (string, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if !d.permitted(r) {
				http.Error(w, needsRoot, http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			start := time.Now()
			out, err := f(r)
			detail("command", "%s after %s, error: %v", path, time.Since(start).Round(time.Millisecond), err) // not what was sent, it may be a code or a PIN
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			fmt.Fprint(w, out)
		})
	}
	text := func(r *http.Request) string { b, _ := io.ReadAll(r.Body); return strings.TrimSpace(string(b)) }
	change("/init", func(r *http.Request) (string, error) {
		var q InitRequest
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return "", err
		}
		return "", d.becomeHub(q)
	})
	for _, op := range []string{"add", "remove", "rename", "access", "share"} {
		change("/"+op, func(r *http.Request) (string, error) { return d.manage(op, text(r), r.Header.Get(pinHeader)) })
	}
	mux.HandleFunc("GET /check", func(w http.ResponseWriter, r *http.Request) {
		if !d.permitted(r) {
			http.Error(w, needsRoot, http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(d.check())
	})
	mux.HandleFunc("GET /report", func(w http.ResponseWriter, r *http.Request) {
		if !d.permitted(r) {
			http.Error(w, needsRoot, http.StatusForbidden)
			return
		}
		fmt.Fprint(w, d.report())
	})
	mux.HandleFunc("GET /icon", func(w http.ResponseWriter, r *http.Request) {
		s, err := d.icon(r.URL.Query().Get("port"), r.URL.Query().Get("on"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		fmt.Fprint(w, s)
	})
	change("/wake", func(r *http.Request) (string, error) { return "", d.wake(text(r)) })
	change("/use", func(r *http.Request) (string, error) { return "", d.setUse(text(r)) })
	change("/services", func(r *http.Request) (string, error) { return "", d.setServices(text(r)) })
	change("/update", func(r *http.Request) (string, error) { return "", d.setUpdates(text(r)) })
	change("/stun", func(r *http.Request) (string, error) { return "", d.setStun(text(r)) })
	change("/pin", func(r *http.Request) (string, error) { return "", d.setPin(text(r)) })
	change("/admin", func(r *http.Request) (string, error) { return "", d.setAdmin(text(r), true) })
	change("/noadmin", func(r *http.Request) (string, error) { return "", d.setAdmin(text(r), false) })
	change("/join", func(r *http.Request) (string, error) { return "", d.join(text(r)) })
	change("/on", func(*http.Request) (string, error) { return "", d.turn(true) })
	change("/off", func(*http.Request) (string, error) { return "", d.turn(false) })
	manager := func(yes bool) func(r *http.Request) (string, error) {
		return func(r *http.Request) (string, error) {
			// A manager must not be able to appoint others.
			if c, ok := r.Context().Value(callerKey{}).(caller); !ok || !c.root {
				return "", errors.New(needsRoot)
			}
			return "", d.allow(text(r), yes)
		}
	}
	change("/allow", manager(true))
	change("/disallow", manager(false))
	d.serveFiles(mux)
	change("/leave", func(*http.Request) (string, error) { return "", d.leave() })
	return mux
}

const maxCalls = 200 // open connections of one user

// serve answers local commands on the socket.
func (d *daemon) serve(l net.Listener) error {
	var mu sync.Mutex
	open, whose := map[any]int{}, map[net.Conn]any{}
	srv := &http.Server{Handler: measured(d.known(d.commands())), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10,
		ConnContext: func(c context.Context, n net.Conn) context.Context {
			uid, ok := callerID(n)
			var who any
			if ok {
				who = uid
				c = context.WithValue(c, callerKey{}, uid)
			}
			mu.Lock()
			defer mu.Unlock()
			if open[who] >= maxCalls { // one user must not take the service from the others
				n.Close()
				return c
			}
			open[who]++
			whose[n] = who
			return c
		},
		ConnState: func(n net.Conn, s http.ConnState) {
			mu.Lock()
			defer mu.Unlock()
			if who, ok := whose[n]; ok && (s == http.StateClosed || s == http.StateHijacked) {
				delete(whose, n)
				if open[who]--; open[who] <= 0 {
					delete(open, who)
				}
			}
		}}
	return srv.Serve(l)
}

// RunDaemon is the service. With names it tells the system names such as laptop.mesh.
func RunDaemon(dir, socket, tunName string, names bool) error {
	if err := openBook(dir); err != nil {
		log.Print("no logbook: ", err)
	}
	d := &daemon{dir: dir, sys: Interface(tunName), quit: func() { os.Exit(3) }, busy: true, update: updater{now: make(chan struct{}, 1)}}
	if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		c.Close()
		return errors.New("the service is already running")
	}
	if tunName != "" && runtime.GOOS == "darwin" { // nothing closes it earlier there. Not above: it would change the block of a running service
		if err := BlockEarly(dir); err != nil {
			log.Print("closing the way past home: ", err)
		}
	}
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if d.tickets, err = openTickets(socket); err != nil {
		return err
	}
	if err := openToAll(socket); err != nil { // every change checks the caller
		return err
	}
	// Commands are answered while the network is still being set up.
	ended := make(chan error, 1)
	go func() { ended <- d.serve(l) }()
	if tunName != "" && runtime.GOOS != "windows" {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		go func() {
			// A newer version is about to take over and asks to keep everything
			// closed until then. An older one would not know the block.
			var asked time.Time
			s := <-stop
			for ; s == syscall.SIGHUP; s = <-stop {
				asked = time.Now()
			}
			keep := time.Since(asked) < time.Minute
			log.Printf("stopping: %v, keep the block: %v", s, keep)
			if !keep {
				ReleaseMesh()
			}
			os.Exit(0)
		}()
	}
	if err := d.resume(); err != nil {
		log.Print(err)
		return err
	}
	d.mu.Lock()
	if d.hub == nil && d.node == nil && tunName != "" {
		ReleaseMesh() // from a crash before this computer has left the mesh
	}
	d.busy = false
	d.mu.Unlock()
	if tunName != "" && names {
		go d.publishNames(namesFile(socket))
	}
	if tunName != "" {
		go d.updateLoop()
	}
	log.Printf("READY as %s", d.status().Role)
	return <-ended
}
