package engine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jehadbaeth/sovmesh/udp"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// station is what hub and node have in common: one WireGuard device.
type station struct {
	onInvalid atomic.Pointer[func()] // the hub has answered a handshake wrongly
	id        byte
	key       []byte
	dev       *device.Device
	net       *netstack.Net // apps, nil when the system's interface is used
	ctl       *netstack.Net // our own traffic with the hub
	own       *netstack.Net // our own traffic with all devices, see files.go
	bind      *pathBind
	route     *router
	done      chan struct{}
	once      sync.Once
}

func keyHex(b64 string) (string, error) {
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(k) != 32 {
		return "", errors.New("bad key")
	}
	return hex.EncodeToString(k), nil
}

func builtInStack(ip netip.Addr) (tun.Device, *netstack.Net, error) {
	t, n, err := netstack.CreateNetTUN([]netip.Addr{ip}, nil, MTU)
	if err != nil {
		return nil, nil, err
	}
	if t, err = newStackTun(t, n); err != nil {
		return nil, nil, err
	}
	return t, n, noRACK(n)
}

// System is what differs between a computer and a phone. The zero value works
// without the system: apps are replaced by a built-in stack, as in tests.
type System struct {
	// Tun opens the network interface for apps.
	Tun func(id byte) (tun.Device, error)
	// Open is Tun for a system where the routes belong to the interface. Reopen
	// asks for a new start, because they have changed.
	Open   func(id byte, r Routes) (tun.Device, error)
	Reopen func()
	// Routes sends other networks into the interface.
	Routes func(Routes) error
	use    Use
	routes *Routes // from before a restart that Reopen asked for
	// Iface keeps our own packets on one network interface.
	Iface string
	// Prepare is called for each of our sockets.
	Prepare udp.Prepare
	// Addrs lists our LAN and IPv6 addresses. Set it where programs may not read
	// them. Then the system also has to report network changes.
	Addrs func(port uint16) []netip.AddrPort
	// DNS lists the name servers of the network in use. Set it where the system
	// sends us all its questions, see dns.go.
	DNS func() []netip.AddrPort
	// Saving is for devices with a battery, see idle.go.
	Saving bool
	// About describes this device to the others. Set it where the usual
	// functions know too little, as on a phone.
	About func() About
	// Got is called when a file has arrived.
	Got func()
	// restAfter is how long a direct path stays without traffic, 0 for 2 minutes.
	restAfter   time.Duration
	secretEvery time.Duration // of quantum.go, 0 for the normal time
}

// Interface is a System with a network interface that the program creates.
func Interface(name string) (s System) {
	if name != "" {
		s.Tun = func(id byte) (tun.Device, error) { return openTun(name, id) }
		s.Prepare, s.Routes = markSocket, routesFor(name)
		if runtime.GOOS == "windows" { // its name service cannot be redirected as on Linux
			s.DNS = systemServers
		}
	}
	return
}

func newStation(id byte, key []byte, sys System, port int) (*station, error) {
	s := &station{id: id, key: key, done: make(chan struct{})}
	var app, ctl tun.Device
	var err error
	if sys.Tun != nil {
		app, err = sys.Tun(id)
	} else {
		app, s.net, err = builtInStack(MeshIP(id))
	}
	if err != nil {
		return nil, fmt.Errorf("network interface: %w", err)
	}
	if ctl, s.ctl, err = builtInStack(ctlIP(id)); err != nil {
		app.Close()
		return nil, err
	}
	own, n, err := ownStack(id)
	if err != nil {
		app.Close()
		ctl.Close()
		return nil, err
	}
	s.own = n
	s.route = newRouter(app, ctl, own, id)
	prepare := sys.Prepare
	if prepare == nil && sys.Iface != "" {
		prepare = bindIface(sys.Iface)
	}
	s.bind = newPathBind(prepare)
	s.dev = device.NewDevice(s.route, s.bind, wgLogger(id, func() {
		if f := s.onInvalid.Load(); f != nil {
			go (*f)() // WireGuard holds locks here
		}
	}))
	if err := s.dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\n", hex.EncodeToString(key), port)); err != nil {
		return nil, err
	}
	if err := s.dev.Up(); err != nil {
		s.stop()
		return nil, err
	}
	return s, nil
}

// stop ends the station and all its loops.
func (s *station) stop() {
	s.once.Do(func() { close(s.done); s.dev.Close() })
}

// pause waits. It returns false when the station has been stopped.
func (s *station) pause(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-s.done:
		return false
	}
}

// endpoints returns each peer's current endpoint by public key in hex.
func (s *station) endpoints() map[string]string {
	out, key := map[string]string{}, ""
	c, _ := s.dev.IpcGet()
	for _, l := range strings.Split(c, "\n") {
		if v, ok := strings.CutPrefix(l, "public_key="); ok {
			key = v
		} else if v, ok := strings.CutPrefix(l, "endpoint="); ok {
			out[key] = v
		}
	}
	return out
}

func (s *station) port() uint16 {
	c, _ := s.dev.IpcGet()
	var p uint16
	for _, l := range strings.Split(c, "\n") {
		if v, ok := strings.CutPrefix(l, "listen_port="); ok {
			_, _ = fmt.Sscan(v, &p)
		}
	}
	return p
}

// UsefulAddr tells whether other devices could reach us at an address: private
// IPv4 in the same network, or global IPv6.
func UsefulAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.Is4() && ip.IsPrivate() && !inMesh(ip) || ip.Is6() && ip.IsGlobalUnicast() && !ip.IsPrivate()
}

func inMesh(ip netip.Addr) bool {
	b := ip.As4()
	return b[0] == 10 && b[1] >= netDirDst && b[1] <= netCtl && b[2] == 0
}

// usable tells real network interfaces from tunnels and container networks.
func usable(i net.Interface) bool {
	return i.Flags&net.FlagUp != 0 && i.Flags&(net.FlagLoopback|net.FlagPointToPoint) == 0 &&
		!slices.ContainsFunc([]string{"docker", "br-", "veth", "virbr", "tailscale", "wg", "tun", "mesh", "vethernet"}, func(p string) bool { return strings.HasPrefix(strings.ToLower(i.Name), p) })
}

// localAddrs lists this machine's LAN and global IPv6 addresses. Tunnels and
// container networks are left out.
func localAddrs(only string, port uint16) (out []netip.AddrPort) {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if only != "" && i.Name != only || !usable(i) {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			ip := p.Addr().Unmap()
			if UsefulAddr(ip) {
				out = append(out, netip.AddrPortFrom(ip, port))
			}
		}
	}
	return
}

type nodeState struct {
	ID       byte             `json:"id"`
	HubKey   string           `json:"hub_key"`
	HubAddrs []netip.AddrPort `json:"hub_addrs"`
	// The provider's port block. Searched once when the hub's port is lost.
	BlockFrom uint16 `json:"block_from,omitempty"`
	BlockTo   uint16 `json:"block_to,omitempty"`
	HubAbout  About  `json:"hub_about,omitzero"`
	HubName   string `json:"hub_name,omitempty"`
	Name      string `json:"name,omitempty"`  // of this device in the mesh
	Admin     bool   `json:"admin,omitempty"` // may manage the mesh
	Share     Share  `json:"share,omitzero"`  // what the hub offers
}

type peerPath struct {
	info     peerInfo
	added    bool
	raceNr   int
	failed   int  // races since the last direct path
	active   bool // race running, or path in use
	started  time.Time
	pong     time.Time
	asked    time.Time // oldest check without an answer
	pinged   time.Time
	good     int
	rtt      time.Duration
	sent     map[uint64]time.Time
	direct   bool
	upAfter  time.Duration
	drops    int
	sealed   []byte    // secret for WireGuard as the hub has sent it
	secretAt time.Time // when WireGuard got one for the first time
}

type node struct {
	*station
	file   string
	iface  string
	only   string // test: "v4", "v6" or "lan" limits the direct candidates
	locals func() []netip.AddrPort

	mu         sync.Mutex
	st         nodeState
	peers      map[byte]*peerPath
	synced     time.Time
	public     netip.AddrPort
	reflector  netip.AddrPort
	lastSearch time.Time
	redialNow  bool
	pingNr     uint64
	seenAt     string
	tag        string        // state of the newest answer
	held       time.Duration // how long the hub may take for the question under way

	about     About
	saver     bool
	restAfter time.Duration
	start     time.Time
	looked    time.Time     // when a person last looked at the status
	news      chan struct{} // ask the hub now
	check     chan struct{} // check the direct paths now

	q            quantum
	secretEvery  time.Duration
	hubAbilities []string
	services     []Service // on the hub
	pages        *pages    // on this computer
	pagesTag     string    // of the list that the hub has
	shut         []uint16  // pages here that the hub cannot reach
	use          Use
	routes       Routes // that are set now
	routeProblem string
	pausedUntil  time.Time // internet through home, see setUse
	namesPort    uint16    // of localNames
	stopNames    func()
	reopening    bool // the app starts us again for other routes
	setRoutes    func(Routes) error
	reopen       func()
	reuse        chan struct{} // look at the routes now
	nearAt       time.Time     // last proof that we are at home, see closeToHub
	nearAsked    time.Time
	nearWhere    string
	limited      bool // we may not reach everything
	ends         int64
	invites      []invite

	probeKey probeKey
	wayMu    sync.Mutex
	ways     map[way]*wayStats
	detour   detour
}

func startNode(key []byte, st nodeState, file, iface, tunName, only string, locals func(uint16) []netip.AddrPort) (*node, error) {
	sys := Interface(tunName)
	sys.Iface = iface
	return startNodeOn(sys, key, st, file, only, locals)
}

func startNodeOn(sys System, key []byte, st nodeState, file, only string, locals func(uint16) []netip.AddrPort) (*node, error) {
	iface := sys.Iface
	if locals == nil {
		locals = sys.Addrs
	}
	var routes Routes
	if sys.Open != nil {
		if sys.Addrs != nil {
			routes = routesWanted(sys.use, st.Share, sys.Addrs(0), st.HubAddrs, netip.AddrPort{}, netip.AddrPort{}, false)
		}
		if sys.routes != nil {
			routes = *sys.routes
		}
		sys.Tun = func(id byte) (tun.Device, error) { return sys.Open(id, routes) }
	}
	if sys.Prepare != nil && iface != "" {
		tie, prepare := bindIface(iface), sys.Prepare
		sys.Prepare = func(fd uintptr) error { return errors.Join(prepare(fd), tie(fd)) }
	}
	s, err := newStation(st.ID, key, sys, 0)
	if err != nil {
		return nil, err
	}
	n := &node{pages: newPages(), use: sys.use, routes: routes, setRoutes: sys.Routes, reopen: sys.Reopen, reuse: make(chan struct{}, 1),
		station: s, file: file, iface: iface, only: only, st: st, peers: map[byte]*peerPath{}, ways: map[way]*wayStats{},
		about: sys.about(), saver: sys.Saving, restAfter: cmp.Or(sys.restAfter, 2*time.Minute), secretEvery: cmp.Or(sys.secretEvery, secretEvery), start: time.Now(), looked: time.Now(), news: make(chan struct{}, 1), check: make(chan struct{}, 1)}
	if locals == nil {
		locals = func(port uint16) []netip.AddrPort { return localAddrs(iface, port) }
	}
	if sys.routes != nil && sys.use.Home && len(routes.Home) == 0 && len(st.Share.Home) > 0 {
		n.nearAt = time.Now() // that was the reason for the restart
	}
	n.locals = func() []netip.AddrPort { return locals(n.port()) }
	s.route.onPong = n.pong
	s.route.onApp = func(byte) { poke(n.news); poke(n.check) }
	s.route.onPing = func(from byte) { // the passive side starts checking now
		n.mu.Lock()
		defer n.mu.Unlock()
		if p := n.peers[from]; p != nil && p.added && !p.active && !p.info.Rest && !n.resting(from) {
			p.active, p.pong, p.asked = true, time.Now(), time.Time{}
			poke(n.check)
		}
	}
	hk, err := keyHex(st.HubKey)
	if err != nil {
		return nil, err
	}
	if n.probeKey, err = newProbeKey(key, st.HubKey); err != nil {
		return nil, err
	}
	s.bind.onProbe = n.onProbe
	s.bind.probeKeys.Store(st.ID, n.probeKey)
	if file != "" {
		n.q.file = filepath.Join(filepath.Dir(file), secretsFile)
	}
	n.loadSecrets()
	n.route.guard.wait.Store(true)
	invalid := n.wrongSecret
	s.onInvalid.Store(&invalid)
	// Everything without a direct path goes to the hub.
	n.bind.set(HubID, &attempt{now: st.HubAddrs})
	if err := s.dev.IpcSet(fmt.Sprintf("public_key=%s\npreshared_key=%x\nendpoint=%s\n%spersistent_keepalive_interval=%d\n",
		hk, n.q.using[:], unknownEndpoint(HubID), n.allowedIPs(routes), n.keepalive())); err != nil {
		return nil, err
	}
	if sys.DNS != nil {
		d, err := newNameServer(n.names, sys)
		if err != nil {
			s.stop()
			return nil, err
		}
		d.home = func() func(context.Context, string, string) (net.Conn, error) {
			if !n.route.no6.Load() {
				return nil
			}
			return n.own.DialContext
		}
		s.route.dns.Store(d)
		go s.route.toPhone(d.tun)
	}
	if sys.Open != nil {
		n.route.outside.Store(routes.Internet || len(routes.Home) > 0)
		n.route.no6.Store(routes.Internet)
	}
	go n.hubLoop()
	go n.routesLoop()
	go n.quantumLoop()
	if iface == "" && sys.Addrs == nil {
		go n.watchNetwork()
		go n.waysLoop()
	}
	go n.pingLoop()
	go n.publicLoop()
	return n, nil
}

func (n *node) hubClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: n.ctl.DialContext, DisableKeepAlives: true}}
}

func (n *node) client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: n.net.DialContext, DisableKeepAlives: true}}
}

// sources tells which of our addresses the system would use towards the hub. It
// changes when a cable is unplugged or another Wi-Fi is joined. Nothing is sent.
func (n *node) sources() (out []netip.Addr) {
	n.mu.Lock()
	to := slices.Clone(n.st.HubAddrs)
	n.mu.Unlock()
	for _, a := range to {
		var s netip.Addr
		if c, err := dialMarked(a); err == nil {
			s = c.LocalAddr().(*net.UDPAddr).AddrPort().Addr().Unmap()
			c.Close()
		}
		out = append(out, s)
	}
	return
}

func (n *node) watchNetwork() {
	for old := n.sources(); n.pause(300 * time.Millisecond); {
		now := n.sources()
		// The hub's list of addresses may have changed, not our network.
		if len(now) == len(old) && !slices.Equal(now, old) && slices.ContainsFunc(now, netip.Addr.IsValid) {
			n.moved()
		}
		old = now
	}
}

// moved chooses all paths again after a change of the network, also when the old
// ones still work. Otherwise a device would stay on mobile data at home.
//
// The WireGuard session stays. For a moment every packet goes to all addresses
// of the hub. The hub takes the first copy, answers where it came from, and
// drops the others as repeated. So the fastest path wins without a handshake.
func (n *node) moved() {
	log.Print("the network has changed, choosing the paths again")
	n.mu.Lock()
	n.bind.via.Store(nil)
	n.bind.short.Store(nil)
	n.bind.set(HubID, &attempt{now: slices.Clone(n.st.HubAddrs), fan: time.Now().Add(fanFor)})
	for id, p := range n.peers {
		p.direct, p.active, p.good = false, false, 0
		n.route.direct[id].Store(false)
	}
	n.redialNow = true
	n.mu.Unlock()
	hk, _ := keyHex(n.st.HubKey)
	_ = n.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\nendpoint=%s\npersistent_keepalive_interval=0\n", hk, unknownEndpoint(HubID)))
	// Changing it from 0 sends a packet at once.
	_ = n.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\npersistent_keepalive_interval=%d\n", hk, n.keepalive()))
	poke(n.news)
}

const fanFor = 2 * time.Second

// hubLoop keeps the hub reachable and follows its instructions.
func (n *node) hubLoop() {
	c := n.hubClient(4 * time.Second)
	lost := time.Now()
	redial := time.Now()
	for ok := true; ok; ok = n.pause(time.Second) {
		err := n.syncOnce(c)
		if errors.Is(err, errPoked) {
			// Not lost, only interrupted. The next answer has a moment to arrive.
			n.mu.Lock()
			n.synced = time.Now().Add(4*time.Second - onlineFor)
			n.mu.Unlock()
			continue
		}
		n.mu.Lock()
		if n.redialNow { // the search has just started
			n.redialNow, redial = false, time.Now()
		}
		if err == nil {
			if n.synced.IsZero() || !n.hubOK() {
				log.Printf("hub connected after %s", time.Since(lost).Round(time.Millisecond))
			}
			n.synced, lost, redial = time.Now(), time.Now(), time.Now()
			n.mu.Unlock()
			go n.leaveDetour()
			continue
		}
		// A full upload queue delays our question for many seconds. While packets
		// still arrive through the hub, a new connection would only interrupt them.
		heard := time.UnixMilli(n.route.viaHub.Load())
		if time.Since(redial) < 8*time.Second || time.Since(heard) < 3*time.Second {
			n.mu.Unlock()
			continue
		}
		// Known addresses first. One port search, then not again for 5 minutes.
		redial = time.Now()
		a := &attempt{now: slices.Clone(n.st.HubAddrs)}
		if n.st.BlockFrom > 0 && time.Since(n.lastSearch) > 5*time.Minute && time.Since(lost) > 14*time.Second {
			for _, h := range n.st.HubAddrs {
				if h.Addr().Is4() && !h.Addr().IsPrivate() {
					for p := int(n.st.BlockFrom); p <= int(n.st.BlockTo) && len(a.search) < 256; p++ {
						a.search = append(a.search, netip.AddrPortFrom(h.Addr(), uint16(p)))
					}
				}
			}
			n.lastSearch = time.Now()
		}
		detail("hub", "known addresses: %v", a.now)
		log.Printf("hub not reachable (%v), trying %d known addresses and %d ports", err, len(a.now), len(a.search))
		n.mu.Unlock()
		if v := n.bind.via.Load(); v != nil { // do not come back to this way soon
			n.wayMu.Lock()
			if w := n.ways[v.way]; w != nil {
				w.shut = time.Now().Add(shutFor)
			}
			n.wayMu.Unlock()
		}
		n.bind.via.Store(nil)
		n.bind.short.Store(nil)
		n.bind.set(HubID, a)
		hk, _ := keyHex(n.st.HubKey)
		_ = n.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\nendpoint=%s\n", hk, unknownEndpoint(HubID)))
	}
}

// greetHub runs when the hub is slow to answer. After a restart the hub does not
// know our session any more and cannot say so. WireGuard itself waits 15 s before
// it starts a new one.
func (n *node) greetHub() {
	if time.Since(time.UnixMilli(n.route.viaHub.Load())) < time.Second {
		return // it is there, only busy
	}
	k, err := base64.StdEncoding.DecodeString(n.st.HubKey)
	if err != nil {
		return
	}
	n.mu.Lock()
	n.q.greeted = time.Now()
	n.mu.Unlock()
	if p := n.dev.LookupPeer(device.NoisePublicKey(k)); p != nil {
		_ = p.SendHandshakeInitiation(false)
	}
}

func (n *node) syncOnce(c *http.Client) error {
	q := syncRequest{Direct: []byte{}, About: n.about, Can: abilities}
	if !n.saver {
		q.Cards = hardware()
	}
	select { // this question carries all the news there is
	case <-n.news:
	default:
	}
	for _, a := range n.locals() {
		v6 := a.Addr().Is6()
		if n.only == "" || n.only == "v6" && v6 || n.only == "lan" && !v6 {
			q.Addrs = append(q.Addrs, a)
		}
	}
	n.mu.Lock()
	if n.only == "" || n.only == "v4" {
		q.Public = n.public
	}
	for id, p := range n.peers {
		if p.direct {
			q.Direct = append(q.Direct, id)
		}
		if n.resting(id) {
			q.Rest = append(q.Rest, id)
		}
	}
	slices.Sort(q.Direct)
	slices.Sort(q.Rest)
	if n.idle() && n.tag != "" {
		q.WaitMS, q.Tag = holdFor.Milliseconds(), n.tag
	}
	n.held = time.Duration(q.WaitMS) * time.Millisecond
	if list := n.pages.list(); slices.Contains(n.hubAbilities, canPages) && (len(list) > 0 || n.pagesTag != "") {
		if q.PagesTag = tagOf(list); q.PagesTag != n.pagesTag {
			q.Pages = &list
		}
	}
	n.mu.Unlock()
	b, _ := json.Marshal(q)
	sent := time.Now()
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	if q.WaitMS > 0 {
		c = n.hubClient(holdFor + 6*time.Second)
		go func() {
			select {
			case <-n.news:
				cancel(errPoked)
			case <-n.done:
				cancel(errPoked)
			case <-ctx.Done():
			}
		}()
	} else {
		defer time.AfterFunc(1500*time.Millisecond, n.greetHub).Stop()
	}
	ask, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+ctlIP(HubID).String()+"/sync", bytes.NewReader(b))
	res, err := c.Do(ask)
	if err != nil {
		if errors.Is(context.Cause(ctx), errPoked) {
			return errPoked
		}
		return err
	}
	defer res.Body.Close()
	var r syncReply
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&r); err != nil {
		return err
	}
	back := (time.Since(sent) - time.Duration(r.HeldMS)*time.Millisecond) / 2 // the answer was on its way for about this long

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seenAt != r.SeenAt || n.reflector != r.Reflector {
		detail("hub", "it sees us at %s, its reflector is %s, answer after %s", r.SeenAt, r.Reflector, time.Since(sent).Round(time.Millisecond))
	}
	r.HubName, r.Name = cleanName(r.HubName), cleanName(r.Name)
	for i := range r.Peers {
		r.Peers[i].Name = cmp.Or(cleanName(r.Peers[i].Name), fmt.Sprintf("device-%d", r.Peers[i].ID))
	}
	n.hubAbilities, n.limited, n.ends, n.services, n.invites = r.Can, r.Limited, r.Ends, cleanServices(r.Services), r.Invites
	n.pagesTag, n.shut = r.PagesTag, r.Shut
	n.reflector, n.seenAt, n.tag = r.Reflector, r.SeenAt, r.Tag
	if r.Block[0] == 0 {
		r.Block = [2]uint16{n.st.BlockFrom, n.st.BlockTo}
	}
	if len(r.HubAddrs) > 0 && !slices.Equal(r.HubAddrs, n.st.HubAddrs) || r.Block != [2]uint16{n.st.BlockFrom, n.st.BlockTo} || r.Hub.clean() != n.st.HubAbout || r.HubName != n.st.HubName || r.Name != n.st.Name || r.Admin != n.st.Admin || !r.Share.equal(n.st.Share) {
		n.st.HubName, n.st.Name, n.st.Admin, n.st.Share = r.HubName, r.Name, r.Admin, r.Share
		defer poke(n.reuse)
		n.st.HubAbout = r.Hub.clean()
		n.st.HubAddrs, n.st.BlockFrom, n.st.BlockTo = r.HubAddrs, r.Block[0], r.Block[1]
		n.save()
	}
	// A device that was removed, or has a new key, must not keep its direct path.
	for id, p := range n.peers {
		if !slices.ContainsFunc(r.Peers, func(i peerInfo) bool { return i.ID == id && i.Key == p.info.Key }) {
			if k, err := keyHex(p.info.Key); err == nil {
				_ = n.dev.IpcSet("public_key=" + k + "\nremove=true\n")
			}
			n.route.direct[id].Store(false)
			n.route.guard.set(id, nil)
			n.bind.set(id, nil)
			delete(n.peers, id)
			log.Printf("device %s was removed", p.info.Name)
		}
	}
	for _, i := range r.Peers {
		p := n.peers[i.ID]
		if p == nil {
			p = &peerPath{sent: map[uint64]time.Time{}}
			n.peers[i.ID] = p
		}
		i.About, i.Services = i.About.clean(), cleanServices(i.Services)
		n.route.guard.set(i.ID, i.Ports)
		if old := p.info; old.Online != i.Online || old.Public != i.Public || old.Rest != i.Rest || !slices.Equal(old.Addrs, i.Addrs) || old.Name != i.Name {
			detail("peer", "%s (%d): online %v, resting %v, public %s, addresses %v, %s %s", i.Name, i.ID, i.Online, i.Rest, i.Public, i.Addrs, i.About.OS, i.About.Version)
		}
		p.info = i
		if i.Rest && (p.direct || p.active) {
			p.direct, p.active, p.good = false, false, 0
			n.route.direct[i.ID].Store(false)
		}
		n.bind.update(i.ID, i)
		if k, err := keyHex(i.Key); err == nil && !p.added {
			// Known to WireGuard before the first race, or it drops the handshake.
			p.added = n.dev.IpcSet(fmt.Sprintf("public_key=%s\nendpoint=%s\nallowed_ip=10.%d.0.%d/32\nallowed_ip=10.%d.0.%d/32\n",
				k, unknownEndpoint(i.ID), netDirSrc, i.ID, netDirDst, i.ID)) == nil
		}
		if p.added {
			n.usePairSecret(p, i)
		}
	}
	n.route.guard.wait.Store(false)
	for _, o := range r.Races {
		if p := n.peers[o.Peer]; p != nil && p.raceNr != o.Nr {
			p.raceNr = o.Nr
			time.AfterFunc(time.Duration(o.InMS)*time.Millisecond-back, func() { n.race(o.Peer, o.Token) })
		}
	}
	return nil
}

func (n *node) save() {
	if n.file == "" {
		return
	}
	b, _ := json.MarshalIndent(n.st, "", " ")
	if err := os.WriteFile(n.file+".new", b, 0o600); err == nil {
		_ = os.Rename(n.file+".new", n.file)
	}
}

// race tries every direct path to one peer. The peer does the same right now.
func (n *node) race(id byte, token [8]byte) {
	// The addresses of this moment, not of the moment the race was ordered. A
	// device that has just started learns its public address in between.
	n.mu.Lock()
	p := n.peers[id]
	if p == nil { // removed since the race was ordered
		n.mu.Unlock()
		return
	}
	i := p.info
	n.mu.Unlock()
	k, err := keyHex(i.Key)
	if err != nil {
		return
	}
	a := &attempt{now: i.Addrs, passive: n.id > i.ID, token: token}
	if i.Public.IsValid() {
		a.primed = []netip.AddrPort{i.Public}
	}
	detail("race", "%s: we start %v, public %s, known %v", i.Name, !a.passive, i.Public, i.Addrs)
	n.mu.Lock()
	p.failed++ // until it works
	// One side has asked for a new path, so ours does not count any more.
	p.direct = false
	n.route.direct[id].Store(false)
	p.active, p.started, p.pong, p.good, p.asked = !a.passive, time.Now(), time.Now(), 0, time.Time{}
	poke(n.check)
	n.mu.Unlock()
	n.bind.set(i.ID, a)
	// The passive side keeps its endpoint: the handshake may already be here, and
	// a reset now would throw away the address the answer has to go to.
	if !a.passive {
		if err := n.dev.IpcSet(fmt.Sprintf("public_key=%s\nupdate_only=true\nendpoint=%s\n", k, unknownEndpoint(i.ID))); err != nil {
			log.Print(err)
			return
		}
		pk, _ := base64.StdEncoding.DecodeString(i.Key) // checked by keyHex
		if w := n.dev.LookupPeer(device.NoisePublicKey(pk)); w != nil {
			_ = w.SendHandshakeInitiation(false)
		}
	}
	won := func() bool { n.mu.Lock(); defer n.mu.Unlock(); return p.direct }
	n.bind.run(i.ID, a, won)
	n.mu.Lock()
	defer n.mu.Unlock()
	if !p.direct && time.Since(p.started) >= raceFor && n.bind.trying(i.ID, a) {
		p.active = false // stay on the hub until the next race
		log.Printf("no direct path to %s, staying on the hub", i.Name)
	}
}

func (n *node) pong(from byte, id uint64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.peers[from]
	if p == nil {
		return
	}
	t, ok := p.sent[id]
	if !ok {
		return
	}
	delete(p.sent, id)
	p.pong, p.rtt, p.asked = time.Now(), time.Since(t), time.Time{}
	p.good++
	if !p.direct && p.good >= 2 { // answered twice, so it works both ways
		p.direct, p.active, p.failed, p.upAfter = true, true, 0, time.Since(p.started)
		n.route.direct[from].Store(true)
		log.Printf("direct path to %s after %s", p.info.Name, p.upAfter.Round(time.Millisecond))
		n.tellHub()
	}
}

// pingLoop checks direct paths. Traffic leaves a path 1.5 s after a check got no
// answer. The checks go on for a while, so a short gap needs no new race.
func (n *node) pingLoop() {
	for {
		n.mu.Lock()
		now, fast := time.Now(), false
		for id, p := range n.peers {
			if p.direct && n.resting(id) {
				p.direct, p.active, p.good = false, false, 0
				n.route.direct[id].Store(false)
				log.Printf("direct path to %s rests", p.info.Name)
				n.tellHub()
			}
			if p.active && !p.direct && now.Sub(p.pong) > raceFor+time.Second {
				p.active = false
			}
			if p.direct && !p.asked.IsZero() && now.Sub(p.asked) > 1500*time.Millisecond {
				p.direct, p.good = false, 0
				p.drops++
				n.route.direct[id].Store(false)
				log.Printf("direct path to %s lost, using the hub", p.info.Name)
				n.tellHub()
			}
			if !p.active {
				continue
			}
			for k, t := range p.sent {
				if now.Sub(t) > 5*time.Second {
					delete(p.sent, k)
				}
			}
			// An unused path that works is only kept open.
			if p.direct && p.asked.IsZero() && n.route.quiet(id) > busyFor {
				if now.Sub(p.pinged) < pingIdle {
					continue
				}
			}
			fast = true
			n.pingNr++
			p.sent[n.pingNr], p.pinged = now, now
			if p.asked.IsZero() {
				p.asked = now
			}
			n.route.sendPing(id, 0, n.pingNr)
		}
		wait := 500 * time.Millisecond
		if !fast {
			wait = 2 * time.Second
			if n.saver && n.idle() {
				wait = 10 * time.Second
			}
		}
		n.mu.Unlock()
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-n.check:
		case <-n.done:
			t.Stop()
			return
		}
		t.Stop()
	}
}

// publicLoop asks the hub's reflector for our external IPv4. It is asked from
// the tunnel port, which also keeps that port open when the hub is on IPv6.
func (n *node) publicLoop() {
	for wait := 200 * time.Millisecond; n.pause(wait); {
		n.mu.Lock()
		to, idle := n.reflector, n.idle()
		n.mu.Unlock()
		if idle { // only needed for direct paths, and those rest
			wait = time.Second
			continue
		}
		if !to.IsValid() {
			continue
		}
		wait = time.Second
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		e, err := n.bind.Discover(ctx, to)
		cancel()
		n.mu.Lock()
		if err != nil {
			e = netip.AddrPort{}
		} else {
			wait = keepEvery
		}
		if n.public != e {
			detail("public", "our external address is %s, asked %s, error: %v", e, to, err)
		}
		n.public = e
		n.mu.Unlock()
	}
}

type peerStatus struct {
	Name     string `json:"name"`
	ID       byte   `json:"id"`
	Online   bool   `json:"online"`
	Path     string `json:"path"`
	Endpoint string `json:"endpoint,omitempty"`
	RTTms    int64  `json:"rtt_ms,omitempty"`
	UpMS     int64  `json:"direct_after_ms,omitempty"`
	Drops    int    `json:"drops"`
	Races    int    `json:"races"`
}

func (n *node) status() map[string]any {
	n.look()
	eps := n.endpoints()
	n.mu.Lock()
	defer n.mu.Unlock()
	hk, _ := keyHex(n.st.HubKey)
	ps := []peerStatus{}
	for id, p := range n.peers {
		s := peerStatus{Name: p.info.Name, ID: id, Online: p.info.Online, Path: "hub", Drops: p.drops, Races: p.raceNr}
		if p.direct {
			k, _ := keyHex(p.info.Key)
			s.Path, s.Endpoint, s.RTTms, s.UpMS = "direct", mask(eps[k]), p.rtt.Milliseconds(), p.upAfter.Milliseconds()
		}
		ps = append(ps, s)
	}
	return map[string]any{"id": n.id, "hub_ok": n.hubOK(), "hub": mask(eps[hk]),
		"public": mask(n.public.String()), "hub_sees": mask(n.seenAt), "peers": ps}
}

// echo answers loss tests on the mesh address.
func (s *station) echo() {
	c, err := s.net.ListenUDP(&net.UDPAddr{Port: 7})
	if err != nil {
		log.Print(err)
		return
	}
	buf := make([]byte, 2000)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return
		}
		_, _ = c.WriteTo(buf[:n], from)
	}
}

// loss sends count packets to a peer's echo and reports what came back.
func (s *station) loss(id byte, count, size int, gap time.Duration) string {
	c, err := s.net.DialUDP(nil, &net.UDPAddr{IP: MeshIP(id).AsSlice(), Port: 7})
	if err != nil {
		return err.Error()
	}
	defer c.Close()
	sent := make([]time.Time, count)
	go func() {
		for i := range count {
			p := make([]byte, size)
			binary.BigEndian.PutUint32(p, uint32(i))
			sent[i] = time.Now()
			_, _ = c.Write(p)
			time.Sleep(gap)
		}
	}()
	buf, miss, rtts := make([]byte, 2000), make([]byte, count), []time.Duration{}
	for i := range miss {
		miss[i] = '.'
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Duration(count)*(gap+time.Millisecond) + 2*time.Second))
	for len(rtts) < count {
		if _, err := c.Read(buf); err != nil {
			break
		}
		if i := binary.BigEndian.Uint32(buf); int(i) < count {
			miss[i] = 'x'
			rtts = append(rtts, time.Since(sent[i]))
		}
	}
	slices.Sort(rtts)
	if len(rtts) == 0 {
		return fmt.Sprintf("0 of %d back", count)
	}
	return fmt.Sprintf("%d of %d back, median %s, worst %s\n%s", len(rtts), count, rtts[len(rtts)/2].Round(100*time.Microsecond), rtts[len(rtts)-1].Round(time.Millisecond), miss)
}

func (n *node) serveMesh() {
	go n.echo()
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintf(w, "node %d", n.id) })
	mux.HandleFunc("/bulk", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.CopyN(w, rand.Reader, 8<<20) })
	l, err := n.net.ListenTCP(&net.TCPAddr{Port: 80})
	if err == nil {
		err = http.Serve(l, mux)
	}
	log.Print(err)
}

// serveStatus is for tests and a later GUI, on this machine only.
func (n *node) serveStatus(addr string) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/status", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(n.status()) })
	if n.net == nil { // the system's own tools can do these tests
		return http.ListenAndServe(addr, mux)
	}
	mux.HandleFunc("/loss", func(w http.ResponseWriter, r *http.Request) {
		id, count, size, gap := byte(0), 200, 100, 5
		q := r.URL.Query()
		_, _ = fmt.Sscan(q.Get("id"), &id)
		_, _ = fmt.Sscan(q.Get("size"), &size)
		_, _ = fmt.Sscan(q.Get("gap"), &gap)
		fmt.Fprintln(w, n.loss(id, count, min(max(size, 4), 1200), time.Duration(gap)*time.Millisecond))
	})
	mux.HandleFunc("/get", func(w http.ResponseWriter, r *http.Request) {
		var id byte
		_, _ = fmt.Sscan(r.URL.Query().Get("id"), &id)
		what := "/hello"
		if r.URL.Query().Has("bulk") {
			what = "/bulk"
		}
		t := time.Now()
		res, err := n.client(30 * time.Second).Get("http://" + MeshIP(id).String() + what)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		c, err := io.Copy(io.Discard, res.Body)
		fmt.Fprintf(w, "%d bytes in %d ms, %.1f Mbit/s, error %v\n", c, time.Since(t).Milliseconds(), float64(c)*8/1e6/time.Since(t).Seconds(), err)
	})
	return http.ListenAndServe(addr, mux)
}

func (n *node) nameOf(id byte) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if p := n.peers[id]; p != nil {
		return p.info.Name
	}
	if id == HubID {
		return cmp.Or(n.st.HubName, "hub")
	}
	return fmt.Sprintf("device-%d", id)
}

// dialMarked asks the system which way our own packets take. Nothing is sent.
func dialMarked(to netip.AddrPort) (net.Conn, error) {
	d := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		return raw.Control(func(fd uintptr) { _ = markSocket(fd) })
	}}
	return d.Dial("udp", to.String())
}
