package engine

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Version of this program. Devices tell each other, so a UI can show which one
// needs an update.
var Version = "0.15.0" // not const: tests of the updates build others

// About is what a device tells the others about itself.
type About struct {
	Host    string `json:"host,omitempty"` // the name the system has, such as "Galaxy S20"
	OS      string `json:"os,omitempty"`   // for people, such as "Android 13"
	Kind    string `json:"kind,omitempty"` // linux, android, windows or darwin
	Version string `json:"version,omitempty"`
}

func aboutThis() About {
	a := About{Kind: runtime.GOOS, OS: runtime.GOOS, Version: Version}
	a.Host, _ = os.Hostname()
	switch runtime.GOOS {
	case "linux":
		a.OS = "Linux"
		b, _ := os.ReadFile("/etc/os-release")
		for _, l := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
				a.OS = strings.Trim(v, `"'`)
			}
		}
	case "windows", "darwin":
		a.OS = systemName()
	}
	return a
}

// clean keeps another device from sending us long or strange texts.
func (a About) clean() About {
	for _, s := range []*string{&a.Host, &a.OS, &a.Kind, &a.Version} {
		r := []rune(strings.Map(func(r rune) rune {
			if !unicode.IsPrint(r) {
				return -1
			}
			return r
		}, *s))
		*s = strings.TrimSpace(string(r[:min(len(r), 60)]))
	}
	return a
}

type DeviceStatus struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	DNS      string `json:"dns,omitempty"` // such as laptop.mesh
	State    string `json:"state"`
	Hub      bool   `json:"hub,omitempty"`
	Waiting  int64  `json:"waiting,omitempty"`   // its code has not been used and ends then, Unix seconds
	LastSeen int64  `json:"last_seen,omitempty"` // Unix seconds, only while offline
	RTTms    int64  `json:"rtt_ms,omitempty"`    // of the direct path
	Sent     uint64 `json:"sent"`                // bytes of apps since the start
	Received uint64 `json:"received"`
	Admin    bool   `json:"admin,omitempty"`   // may manage the mesh, only known on the hub
	Access   string `json:"access,omitempty"`  // what it may reach if that is not all, only for those who manage
	Ends     int64  `json:"ends,omitempty"`    // it is removed then, Unix seconds
	Wakes    bool   `json:"wakes,omitempty"`   // is off and can be woken
	Files    bool   `json:"files,omitempty"`   // can receive files
	Quantum  bool   `json:"quantum,omitempty"` // the way there is safe from quantum computers too
	// Of the session in use, which is the one with the hub if the way goes through it. Unix seconds.
	Handshake int64  `json:"handshake,omitempty"`
	Key       string `json:"key,omitempty"` // public key of the device
	About
}

// Offers is Share for a UI.
type Offers struct {
	Internet bool `json:"internet,omitempty"`
	Home     bool `json:"home,omitempty"`
}

type Status struct {
	Role      string         `json:"role"` // none, hub or device
	Address   string         `json:"address,omitempty"`
	HubOK     bool           `json:"hub_ok"`
	Me        About          `json:"me"`
	Name      string         `json:"name,omitempty"` // of this device in the mesh
	Key       string         `json:"key,omitempty"`  // its public key
	Hub       *DeviceStatus  `json:"hub,omitempty"`  // on a device
	Devices   []DeviceStatus `json:"devices"`
	Starting  bool           `json:"starting,omitempty"`   // the network is being set up
	Problem   string         `json:"problem,omitempty"`    // why it failed
	Off       bool           `json:"off,omitempty"`        // joined, but switched off by a person
	Admin     bool           `json:"admin,omitempty"`      // this device may add, remove and rename devices
	Limited   bool           `json:"limited,omitempty"`    // this device may not reach everything
	Ends      int64          `json:"ends,omitempty"`       // and is removed then, Unix seconds
	Can       []string       `json:"can,omitempty"`        // what the hub can do
	Offers    Offers         `json:"offers,omitzero"`      // what the hub offers this device, or on the hub all
	Use       Use            `json:"use,omitzero"`         // what this device sends through home
	MayPause  bool           `json:"may_pause,omitempty"`  // see setUse
	Paused    int64          `json:"paused,omitempty"`     // until then the internet does not go through home
	UseError  string         `json:"use_error,omitempty"`  // why that does not work
	Services  []Service      `json:"services,omitempty"`   // web pages on all computers
	Shows     bool           `json:"shows,omitempty"`      // this computer tells the others about its pages
	Newer     string         `json:"newer,omitempty"`      // a version that another device has already
	Updates   *Updates       `json:"updates,omitempty"`    // see update.go
	FilesNr   uint64         `json:"files_nr"`             // changes with every change of the list of files
	PinSet    bool           `json:"pin_set,omitempty"`    // on the hub: whether other devices can manage the mesh at all
	Stun      string         `json:"stun,omitempty"`       // on the hub: the server that tells its IPv4 address, or none
	MayChange bool           `json:"may_change,omitempty"` // whether the caller may change things
}

func (s *station) traffic(x *DeviceStatus, id byte) {
	x.Sent, x.Received = s.route.sent[id].Load(), s.route.received[id].Load()
}

func (s System) about() About {
	if s.About != nil {
		return s.About().clean()
	}
	return aboutThis().clean()
}

func (d *daemon) about() About {
	return d.sys.about()
}

func (d *daemon) status() Status {
	shows := d.sys.Tun != nil && !d.sys.Saving && d.showsPages()
	updates := d.updates()
	d.mu.Lock()
	h, n, c, starting, problem := d.hub, d.node, d.conf, !d.starting.IsZero(), d.problem
	d.mu.Unlock()
	s := Status{Role: "none", Shows: shows, Updates: updates, FilesNr: d.files().nr.Load(), Starting: starting, Problem: problem, Me: d.about(), Devices: []DeviceStatus{}}
	switch {
	case h != nil:
		s.Role, s.Address, s.HubOK = "hub", MeshIP(HubID).String(), true
		s.Name, s.Admin, s.Can = cmp.Or(c.Name, "hub"), true, abilities
		s.PinSet, s.Stun = c.Pin != nil, cmp.Or(c.Stun, DefaultStun)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.st != nil {
			s.Key = publicKey(h.st.key)
		}
		s.Services = at(HubID, h.pages.list(), nil)
		for id, m := range h.members {
			if list, _ := m.told.reachable(); m.limit == nil {
				s.Services = append(s.Services, at(id, list, nil)...)
			}
		}
		s.Offers = Offers{c.ShareInternet, c.ShareHome}
		made := h.st.handshakes()
		for _, v := range c.Devices {
			x := DeviceStatus{Key: v.Key, Name: v.Name, DNS: v.Name + nameSuffix, Address: MeshIP(v.ID).String(), State: "offline", About: v.About, Admin: v.Admin}
			if m := h.members[v.ID]; m != nil && time.Since(m.seen) < onlineFor {
				x.Files = m.can(canFiles)
				x.State, x.Quantum, x.Handshake = "online", protected(made, m.Key, m.secretAt), handshakeAt(made, m.Key)
			} else if !v.Until.IsZero() {
				x.waitFor(v.Until)
			} else if m != nil && !m.seen.IsZero() {
				x.LastSeen = m.seen.Unix()
			}
			x.Wakes = x.State == "offline" && len(v.Cards) > 0
			if x.Access = v.Limit.text(h.nameOf); v.Limit == nil && v.Ends.IsZero() {
				x.Access = ""
			}
			if !v.Ends.IsZero() {
				x.Ends = v.Ends.Unix()
			}
			h.st.traffic(&x, v.ID)
			s.Devices = append(s.Devices, x)
		}
	case n != nil:
		n.look()
		n.mu.Lock()
		defer n.mu.Unlock()
		s.Role, s.Address, s.HubOK = "device", MeshIP(n.id).String(), n.hubOK()
		s.Name, s.Admin, s.Key = n.st.Name, n.st.Admin, publicKey(n.key)
		s.Services, s.Use, s.UseError = append(at(HubID, n.services, nil), at(n.id, n.pages.list(), n.shut)...), n.use, n.problem()
		for id, p := range n.peers {
			s.Services = append(s.Services, at(id, p.info.Services, nil)...)
		}
		s.MayPause = n.use.Internet && n.mayPause()
		if time.Now().Before(n.pausedUntil) {
			s.Paused = n.pausedUntil.Unix()
		}
		s.Offers = Offers{n.st.Share.Internet, len(n.st.Share.Home) > 0}
		s.Limited, s.Ends, s.Can = n.limited, n.ends, n.hubAbilities
		hub := cmp.Or(n.st.HubName, "hub")
		made := n.handshakes()
		viaHub := !n.q.using.none() && protected(made, n.st.HubKey, n.q.since)
		s.Hub = &DeviceStatus{Key: n.st.HubKey, Name: hub, DNS: hub + nameSuffix, Hub: true, Address: MeshIP(HubID).String(), State: "offline", About: n.st.HubAbout}
		if s.HubOK {
			s.Hub.State, s.Hub.Quantum, s.Hub.Files, s.Hub.Handshake = "online", viaHub, n.hubCan(canFiles), handshakeAt(made, n.st.HubKey)
		}
		n.traffic(s.Hub, HubID)
		for id, p := range n.peers {
			x := DeviceStatus{Key: p.info.Key, Name: p.info.Name, DNS: p.info.Name + nameSuffix, Address: MeshIP(id).String(), State: "offline", LastSeen: p.info.LastSeen, Wakes: p.info.Wakes && !p.info.Online, Files: p.info.Online && slices.Contains(p.info.Can, canFiles), Access: p.info.Access, Ends: p.info.Ends, About: p.info.About}
			if p.direct {
				x.State, x.RTTms, x.Quantum = "direct", p.rtt.Milliseconds(), protected(made, p.info.Key, p.secretAt)
				x.Handshake = handshakeAt(made, p.info.Key)
			} else if p.info.Online {
				x.State, x.Quantum = "through the hub", viaHub && p.info.Quantum
				x.Handshake = handshakeAt(made, n.st.HubKey)
			}
			n.traffic(&x, id)
			s.Devices = append(s.Devices, x)
		}
		for _, i := range n.invites {
			if t := time.Unix(i.Until, 0); time.Now().Before(t) { // the hub may be out of reach
				x := DeviceStatus{Name: i.Name, DNS: i.Name + nameSuffix, Address: MeshIP(i.ID).String(), Access: i.Access, Ends: i.Ends}
				x.waitFor(t)
				s.Devices = append(s.Devices, x)
			}
		}
	}
	slices.SortFunc(s.Services, func(a, b Service) int { return cmp.Or(strings.Compare(a.Address, b.Address), int(a.Port)-int(b.Port)) })
	if s.Role == "none" {
		if b, err := os.ReadFile(d.file("node.json")); err == nil { // an app has its own switch
			var st nodeState
			if json.Unmarshal(b, &st) == nil {
				s.Off, s.Address = !starting, MeshIP(st.ID).String()
			}
		}
	}
	for _, v := range append(slices.Clone(s.Devices), hubOr(s.Hub)...) {
		if newer(v.Version, cmp.Or(s.Newer, Version)) {
			s.Newer = v.Version
		}
	}
	slices.SortFunc(s.Devices, func(a, b DeviceStatus) int { return strings.Compare(a.Name, b.Name) })
	return s
}

func (x *DeviceStatus) waitFor(t time.Time) {
	x.State, x.Waiting = "waiting for its code, until "+t.Format("15:04"), t.Unix()
}

func hubOr(h *DeviceStatus) []DeviceStatus {
	if h == nil {
		return nil
	}
	return []DeviceStatus{*h}
}

// Pong is the result of one Ping.
type Pong struct {
	MS     float64 `json:"ms"`
	Direct bool    `json:"direct"` // the way there; false: through the hub
}

const (
	appPing = 2
	appPong = 3
)

// measure takes the time to a device and back on the way that apps use now. It
// counts as use, so it also wakes a resting direct path.
func (r *router) measure(to byte, wait time.Duration, done <-chan struct{}) (p Pong, err error) {
	id := r.pingNr.Add(1)
	ch := make(chan struct{}, 1)
	r.waiting.Store(id, ch)
	defer r.waiting.Delete(id)
	hub := to == HubID || r.me == HubID // nothing lies between the hub and a device
	short := !hub && r.direct[to].Load()
	p.Direct = hub || short
	r.used(to)
	start := time.Now()
	r.sendCheck(to, appPing, id, short)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ch:
		p.MS = float64(time.Since(start).Microseconds()) / 1000
		return p, nil
	case <-done:
	case <-t.C:
	}
	return p, errors.New("no answer")
}

// appCheck handles a ping that travelled like the packets of apps.
func (r *router) appCheck(p []byte) {
	if len(p) < 29 {
		return
	}
	id := binary.BigEndian.Uint64(p[21:29])
	switch from := p[15]; p[20] {
	case appPing:
		r.used(from)
		r.sendCheck(from, appPong, id, from != HubID && r.me != HubID && r.direct[from].Load())
	case appPong:
		if c, ok := r.waiting.Load(id); ok {
			select {
			case c.(chan struct{}) <- struct{}{}:
			default:
			}
		}
	}
}

// find understands the name of a device, "hub", or a mesh address.
func (d *daemon) find(what string) (byte, *station, error) {
	d.mu.Lock()
	h, n := d.hub, d.node
	d.mu.Unlock()
	if h == nil && n == nil {
		return 0, nil, errors.New("this device is not connected to a mesh")
	}
	what = strings.TrimSuffix(what, nameSuffix)
	a, err := netip.ParseAddr(what)
	ip := err == nil && a.Is4()
	match := func(id byte, name string) bool { return name == what || ip && a == MeshIP(id) }
	if h != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		for id, m := range h.members {
			if match(id, m.Name) {
				return id, h.st, nil
			}
		}
		return 0, nil, fmt.Errorf("there is no device called %s", what)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, p := range n.peers {
		if match(id, p.info.Name) {
			return id, n.station, nil
		}
	}
	if match(HubID, "hub") || match(HubID, n.st.HubName) || what != "" && what == n.st.HubAbout.Host {
		return HubID, n.station, nil
	}
	return 0, nil, fmt.Errorf("there is no device called %s", what)
}

func (d *daemon) ping(what string) (Pong, error) {
	id, s, err := d.find(what)
	if err != nil {
		return Pong{}, err
	}
	return s.route.measure(id, 3*time.Second, s.done)
}

// deviceAbout stores what a device says about itself, so that it is still known
// while the device is off. It runs while the hub is locked.
func (d *daemon) deviceAbout(id byte, a About) {
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Devices = slices.Clone(c.Devices)
	if i := slices.IndexFunc(c.Devices, func(o Device) bool { return o.ID == id }); i >= 0 && c.Devices[i].About != a {
		c.Devices[i].About = a
		_ = d.save(c) // not important enough to fail
	}
}

func pongJSON(p Pong) string { b, _ := json.Marshal(p); return string(b) }
