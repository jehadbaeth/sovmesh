package engine

import (
	"bytes"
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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// daemon is the background service. It starts without a role and becomes the
// hub or a device on request. A command line, and later a GUI, talks to it over
// a local socket. Everybody may ask for the status, only root may change things.
type daemon struct {
	dir  string
	sys  System
	quit func() // ends the program, the service manager starts it again

	mu   sync.Mutex
	hub  *hub
	node *node
	conf hubConfig
	busy bool
}

type hubConfig struct {
	Port      int      `json:"port"`
	BlockFrom int      `json:"block_from,omitempty"`
	BlockTo   int      `json:"block_to,omitempty"`
	LastID    byte     `json:"last_id"` // numbers are not given out again soon
	Devices   []Device `json:"devices"`
}

func (d *daemon) file(name string) string { return filepath.Join(d.dir, name) }

func writeFile(path string, v any) error {
	b, ok := v.([]byte)
	if !ok {
		var err error
		if b, err = json.MarshalIndent(v, "", " "); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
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
	defer d.mu.Unlock()
	if b, err := os.ReadFile(d.file("hub.json")); err == nil {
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
	h.joined = d.deviceJoined
	for _, v := range d.conf.Devices {
		if !v.Until.IsZero() && time.Now().After(v.Until) {
			continue
		}
		if err := h.admit(v); err != nil {
			return err
		}
	}
	holdHub(s, h, d.file("external"), d.conf.Port, d.conf.BlockFrom, d.conf.BlockTo)
	// Last, because a joining device locks the hub first and then us.
	if err := h.listen(); err != nil {
		return err
	}
	d.hub = h
	go d.expire()
	return nil
}

func (d *daemon) startNode(st nodeState) error {
	k, err := d.loadKey()
	if err != nil {
		return err
	}
	d.node, err = startNodeOn(d.sys, k, st, d.file("node.json"), "", nil)
	return err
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
			if !v.Until.IsZero() && time.Now().After(v.Until) {
				_ = d.remove(v.Name)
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
	if d.hub != nil || d.node != nil || d.busy {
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
	k := newPrivateKey()
	if q.Key != "" {
		if k, err = base64.StdEncoding.DecodeString(q.Key); err != nil || len(k) != 32 {
			return errors.New("bad key")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	c := hubConfig{Port: q.Port, BlockFrom: q.BlockFrom, BlockTo: q.BlockTo, LastID: HubID, Devices: q.Devices}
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
		return err
	}
	return d.save(c)
}

func (d *daemon) add(name string) (string, error) {
	if !goodName.MatchString(name) {
		return "", errors.New("a name has up to 31 small letters, digits and dashes")
	}
	d.mu.Lock()
	h, c := d.hub, d.conf
	d.mu.Unlock()
	if h == nil {
		return "", errors.New("only the hub can add devices")
	}
	if slices.ContainsFunc(c.Devices, func(v Device) bool { return v.Name == name }) {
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
	err := d.save(c)
	d.mu.Unlock()
	if err == nil {
		h.expel(id) // without our lock, the hub calls us with its own
	}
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
	defer d.mu.Unlock()
	return d.startNode(st)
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
		if res, err = client.Post("http://"+ctlIP(HubID).String()+"/join", "application/json", bytes.NewReader(body)); err == nil {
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
	err = errors.Join(d.saveKey(own), writeFile(d.file("node.json"), st))
	d.mu.Unlock()
	time.Sleep(joinPause) // the hub changes to the new key
	return st, err
}

func (d *daemon) leave() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy {
		return errors.New("busy, please try again")
	}
	for _, f := range []string{"hub.json", "node.json", "key", "external"} {
		if err := os.Remove(d.file(f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	time.AfterFunc(300*time.Millisecond, d.quit)
	return nil
}

type DeviceStatus struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	State   string `json:"state"`
}

type Status struct {
	Role    string         `json:"role"` // none, hub or device
	Address string         `json:"address,omitempty"`
	HubOK   bool           `json:"hub_ok"`
	Devices []DeviceStatus `json:"devices"`
}

func (d *daemon) status() Status {
	d.mu.Lock()
	h, n, c := d.hub, d.node, d.conf
	d.mu.Unlock()
	s := Status{Role: "none", Devices: []DeviceStatus{}}
	switch {
	case h != nil:
		s.Role, s.Address, s.HubOK = "hub", MeshIP(HubID).String(), true
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, v := range c.Devices {
			x := DeviceStatus{v.Name, MeshIP(v.ID).String(), "offline"}
			if m := h.members[v.ID]; m != nil && time.Since(m.seen) < onlineFor {
				x.State = "online"
			} else if !v.Until.IsZero() {
				x.State = "waiting for its code, until " + v.Until.Format("15:04")
			}
			s.Devices = append(s.Devices, x)
		}
	case n != nil:
		n.mu.Lock()
		defer n.mu.Unlock()
		s.Role, s.Address, s.HubOK = "device", MeshIP(n.id).String(), time.Since(n.synced) < onlineFor
		for id, p := range n.peers {
			x := DeviceStatus{p.info.Name, MeshIP(id).String(), "offline"}
			if p.direct {
				x.State = "direct"
			} else if p.info.Online {
				x.State = "through the hub"
			}
			s.Devices = append(s.Devices, x)
		}
		slices.SortFunc(s.Devices, func(a, b DeviceStatus) int { return strings.Compare(a.Name, b.Name) })
	}
	return s
}

type callerKey struct{}

// serve answers local commands on the socket.
func (d *daemon) serve(l net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(d.status()) })
	change := func(path string, f func(r *http.Request) (string, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			if ok, _ := r.Context().Value(callerKey{}).(bool); !ok {
				http.Error(w, "this needs root, please use sudo", http.StatusForbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			out, err := f(r)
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
	change("/add", func(r *http.Request) (string, error) { return d.add(text(r)) })
	change("/remove", func(r *http.Request) (string, error) { return "", d.remove(text(r)) })
	change("/join", func(r *http.Request) (string, error) { return "", d.join(text(r)) })
	change("/leave", func(*http.Request) (string, error) { return "", d.leave() })
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(c context.Context, n net.Conn) context.Context {
			return context.WithValue(c, callerKey{}, mayChange(n))
		}}
	return srv.Serve(l)
}

func RunDaemon(dir, socket, tunName string) error {
	d := &daemon{dir: dir, sys: Interface(tunName), quit: func() { os.Exit(3) }}
	if err := d.resume(); err != nil {
		return err
	}
	if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		c.Close()
		return errors.New("the service is already running")
	}
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o666); err != nil { // every change checks the caller
		return err
	}
	log.Printf("READY as %s", d.status().Role)
	return d.serve(l)
}
