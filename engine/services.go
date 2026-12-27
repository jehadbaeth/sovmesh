package engine

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Every computer looks for web pages on itself, so that a person finds them
// without typing a port. It only knocks on its own address, and tells the hub.
// The hub knocks too, from outside, because a firewall there may keep everybody
// out. It tells a device about a page only if the device may reach it.

// Service is a web page on one of the computers.
type Service struct {
	Port uint16 `json:"port"`
	Name string `json:"name"`
	TLS  bool   `json:"tls,omitempty"`
	Icon string `json:"icon,omitempty"` // changes with the picture, see icon.go
	// Only for the UI:
	Address string `json:"address,omitempty"` // of the computer
	Closed  bool   `json:"closed,omitempty"`  // on this computer, and the others do not get through to it
}

const (
	canPages      = "pages" // of other computers than the hub
	maxServices   = 40
	servicesEvery = time.Minute
	// A computer that somebody works with is not disturbed each minute.
	servicesRest = 5 * time.Minute
)

// pages is what a computer has found on itself.
type pages struct {
	mu     sync.Mutex
	found  []Service
	icons  map[uint16]icon // never changed, only replaced
	look   chan struct{}   // now
	titles map[uint16]*pageTitle
}

type pageTitle struct {
	name    string
	changed []time.Time
}

func newPages() *pages { return &pages{look: make(chan struct{}, 1)} }

func (p *pages) list() []Service {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.found
}

func (p *pages) picture(port uint16) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.icons[port].png
}

// steady keeps the name of a page whose title moves all the time, such as one
// that shows the number of messages. Each change would wake every phone.
func (p *pages) steady(found []Service, now time.Time) {
	old := p.titles
	p.titles = map[uint16]*pageTitle{}
	for i := range found {
		s := &found[i]
		t := old[s.Port]
		if t == nil {
			t = &pageTitle{name: s.Name}
		}
		t.changed = slices.DeleteFunc(t.changed, func(at time.Time) bool { return now.Sub(at) > time.Hour })
		if t.name != s.Name && len(t.changed) < 3 {
			t.name, t.changed = s.Name, append(t.changed, now)
		}
		s.Name = t.name
		p.titles[s.Port] = t
	}
}

// tagOf is short and changes with the list.
func tagOf(s []Service) string {
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// cleanServices takes a list from another device.
func cleanServices(in []Service) []Service {
	out := []Service{}
	for _, s := range in[:min(len(in), maxServices)] {
		s.Name = About{Host: s.Name}.clean().Host
		if len(s.Icon) > 64 || !plainWord.MatchString(s.Icon) {
			s.Icon = ""
		}
		s.Address, s.Closed = "", false
		if s.Port != 0 && s.Name != "" && !slices.ContainsFunc(out, func(o Service) bool { return o.Port == s.Port }) {
			out = append(out, s)
		}
	}
	return out
}

var plainWord = regexp.MustCompile(`^[0-9a-f]*$`)

// at adds the address of the computer, for a UI.
func at(id byte, in []Service, shut []uint16) (out []Service) {
	for _, s := range in {
		s.Address, s.Closed = MeshIP(id).String(), slices.Contains(shut, s.Port)
		out = append(out, s)
	}
	return
}

var title = regexp.MustCompile(`(?is)<title[^>]*>(.{1,300}?)</title>`)

// What a page says about its first screen is not its name.
var signIn = regexp.MustCompile(`(?i)^(?:log ?in|sign ?in)\s*[-|:·–—]\s*|\s*[-|:·–—]?\s+(?:log ?in|sign ?in)$`)

func tidyTitle(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if t := signIn.ReplaceAllString(s, ""); t != "" {
		return t
	}
	return s
}

// Ports that are never web pages for people. Knocking there only fills logs, and
// a printer would print it.
var notWeb = []uint16{21, 22, 25, 53, 110, 111, 139, 143, 445, 465, 587, 631, 515, 873, 993, 995, 2049, 3306, 5355, 5432, 6379, 9100, 11211, 27017, ownPort}

// commonPorts are tried where the system does not tell which ports are open.
var commonPorts = []uint16{80, 81, 443, 3000, 3001, 3010, 5000, 5001, 5055, 5601, 6767, 7878, 8000, 8006, 8080, 8081, 8083, 8088, 8089, 8090, 8096, 8112, 8123, 8181, 8200, 8384, 8443, 8686, 8787, 8888, 8920, 8989, 9000, 9090, 9091, 9443, 9696, 10000, 19999, 32400}

// listening reads the open TCP ports that a mesh address can reach. everywhere
// are those that are open on all addresses.
func listening(me netip.Addr) (all, everywhere []uint16) {
	nobody := netip.AddrFrom4([4]byte{255, 255, 255, 255})
	switch runtime.GOOS {
	case "windows", "darwin":
		text := netstat()
		if all = parseNetstat(text, me); len(all) == 0 {
			return commonPorts, nil
		}
		return all, parseNetstat(text, nobody)
	}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, _ := os.ReadFile(f)
		all, everywhere = append(all, parseListening(string(b), me)...), append(everywhere, parseListening(string(b), nobody)...)
	}
	slices.Sort(all)
	return slices.Compact(all), everywhere
}

func parseListening(s string, me netip.Addr) (out []uint16) {
	b := me.As4()
	mine := fmt.Sprintf("%02X%02X%02X%02X", b[3], b[2], b[1], b[0])
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 || f[3] != "0A" {
			continue
		}
		addr, port, _ := strings.Cut(f[1], ":")
		n, err := strconv.ParseUint(port, 16, 16)
		if err == nil && (strings.Trim(addr, "0") == "" || strings.HasSuffix(addr, mine)) {
			out = append(out, uint16(n))
		}
	}
	return
}

func netstat() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "/usr/sbin/netstat", "-an", "-p", "tcp")
	if runtime.GOOS == "windows" {
		c = exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), "System32", "netstat.exe"), "-an", "-p", "TCP")
	}
	b, _ := c.Output()
	return string(b)
}

// parseNetstat reads what Windows and macOS print. The words on Windows depend on
// its language, but only an open port has nobody at the other end.
func parseNetstat(s string, me netip.Addr) (out []uint16) {
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		local, other := "", ""
		switch {
		case len(f) >= 4 && f[0] == "TCP":
			local, other = f[1], f[2]
			if !strings.HasSuffix(other, ":0") {
				continue
			}
		case len(f) >= 6 && strings.HasPrefix(f[0], "tcp") && f[5] == "LISTEN":
			local = f[3]
		default:
			continue
		}
		i := strings.LastIndexAny(local, ":.")
		if i < 0 {
			continue
		}
		host := local[:i]
		n, err := strconv.ParseUint(local[i+1:], 10, 16)
		if err == nil && n != 0 && slices.Contains([]string{"*", "0.0.0.0", "[::]", me.String()}, host) {
			out = append(out, uint16(n))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// findServices asks every open port for a page. The pictures known from last
// time are not fetched again each minute.
func findServices(ctx context.Context, me netip.Addr, ports, everywhere []uint16, known map[uint16]icon) ([]Service, map[uint16]icon) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	out, icons := []Service{}, map[uint16]icon{}
	slots := make(chan struct{}, 8)
	ports = slices.DeleteFunc(slices.Clone(ports), func(p uint16) bool { return slices.Contains(notWeb, p) })
	for _, p := range ports[:min(len(ports), 100)] {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			for _, tls := range []bool{false, true} {
				if name, picture, ok := look(ctx, me, p, slices.Contains(everywhere, p), tls); ok {
					i := known[p]
					if i.name != name || time.Now().After(i.next) {
						i = newIcon(name, picture())
					}
					mu.Lock()
					out = append(out, Service{Port: p, Name: name, TLS: tls, Icon: i.hash})
					icons[p] = i
					mu.Unlock()
					return
				}
			}
		})
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b Service) int { return int(a.Port) - int(b.Port) })
	return out[:min(len(out), maxServices)], icons
}

// look returns the title of a page, and a way to get its picture.
func look(ctx context.Context, me netip.Addr, port uint16, everywhere, secure bool) (string, func() []byte, bool) {
	at := netip.AddrPortFrom(me, port).String()
	// Some systems do not let a program reach its own computer over the mesh
	// address, though the others get through. Whoever listens there on all
	// addresses also listens on this one.
	home := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // our own computer, and only a title
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { // wherever a page wants to send us
			c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", at)
			if err != nil && everywhere {
				c, err = (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", home)
			}
			return c, err
		},
	}, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || r.URL.Host != via[0].URL.Host || r.URL.Scheme != via[0].URL.Scheme {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	scheme := "http"
	if secure {
		scheme = "https"
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+at+"/", nil)
	if err != nil {
		return "", nil, false
	}
	r.Header.Set("User-Agent", "sovmesh")
	res, err := c.Do(r)
	if err != nil {
		return "", nil, false
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	page := strings.Contains(res.Header.Get("Content-Type"), "text/html")
	if res.StatusCode == http.StatusBadRequest && !secure && strings.Contains(strings.ToLower(string(b)), "https") {
		return "", nil, false // it wants TLS
	}
	moved := res.StatusCode >= 300 && res.StatusCode < 400
	if !page && !moved || res.StatusCode == http.StatusNotFound || res.StatusCode >= 500 {
		return "", nil, false
	}
	name := ""
	if m := title.FindSubmatch(b); m != nil {
		name = html.UnescapeString(string(m[1]))
	}
	name = About{Host: tidyTitle(name)}.clean().Host
	if name == "" {
		name = fmt.Sprintf("Page on port %d", port)
	}
	picture := func() []byte { return fetchIcon(ctx, &c, res.Request.URL, iconLinks(b)) }
	return name, picture, true
}

// loop looks once a minute. A quiet computer is asked less often as long as no
// port opens or closes. changed is called after a new result.
func (p *pages) loop(done <-chan struct{}, me netip.Addr, quiet bool, wanted func() bool, changed func()) {
	var before []uint16
	var moved, asked time.Time
	for {
		found, icons, now, skip := []Service{}, map[uint16]icon{}, time.Now(), false
		if wanted() {
			ports, everywhere := listening(me)
			if !slices.Equal(ports, before) {
				before, moved = ports, now
			}
			// A page may need a while until it answers.
			if skip = quiet && now.Sub(moved) > servicesRest && now.Sub(asked) < servicesRest; !skip {
				asked = now
				p.mu.Lock()
				known := p.icons
				p.mu.Unlock()
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				found, icons = findServices(ctx, me, ports, everywhere, known)
				cancel()
			}
		} else {
			asked = time.Time{}
		}
		if !skip {
			p.mu.Lock()
			p.steady(found, now)
			news := !slices.Equal(found, p.found)
			p.found, p.icons = found, icons
			p.mu.Unlock()
			if news {
				detail("services", "pages on this computer: %v", found)
				changed()
			}
		}
		select {
		case <-done:
			return
		case <-p.look:
			asked = time.Time{}
		case <-time.After(servicesEvery):
		}
	}
}

// allowed leaves out what a limited device cannot open.
func allowed(all []Service, l *limit, on byte) []Service {
	if l == nil {
		return all
	}
	return slices.DeleteFunc(slices.Clone(all), func(s Service) bool {
		return !slices.ContainsFunc(l.ports(on), func(p portRange) bool { return p[0] <= s.Port && s.Port <= p[1] })
	})
}

func (h *hub) servicesFor(l *limit) []Service { return allowed(h.pages.list(), l, HubID) }

// told is what a computer has told about its pages, and what the hub has seen
// of them itself.
type toldPages struct {
	list  []Service
	tag   string
	at    time.Time
	tried map[uint16]time.Time
	open  map[uint16]bool
}

// take stores a new list. Callers hold h.mu.
func (t *toldPages) take(tag string, list []Service, now time.Time) {
	// At once each time would let one device keep all the others awake.
	if tag == t.tag || len(tag) > 64 || now.Sub(t.at) < changeEvery {
		return
	}
	t.list, t.tag, t.at = cleanServices(list), tag, now
	for port := range t.tried {
		if !slices.ContainsFunc(t.list, func(s Service) bool { return s.Port == port }) {
			delete(t.tried, port)
			delete(t.open, port)
		}
	}
}

// reachable is what others can open, and shut lists the rest.
func (t *toldPages) reachable() (out []Service, shut []uint16) {
	for _, s := range t.list {
		if t.open[s.Port] {
			out = append(out, s)
		} else if !t.tried[s.Port].IsZero() {
			shut = append(shut, s.Port)
		}
	}
	return
}

const (
	knockAgain = 10 * time.Minute
	knockSoon  = time.Minute // after it was shut
)

// knockLoop tries the pages of the other computers as another device would.
func (h *hub) knockLoop() {
	type door struct {
		m    *member
		port uint16
	}
	for h.st.pause(2 * time.Second) {
		var doors []door
		now := time.Now()
		h.mu.Lock()
		for _, m := range h.members {
			if m.limit != nil || now.Sub(m.seen) >= onlineFor { // those of a guest are not shown
				continue
			}
			for _, s := range m.told.list {
				wait := knockSoon
				if m.told.open[s.Port] {
					wait = knockAgain
				}
				if now.Sub(m.told.tried[s.Port]) >= wait {
					doors = append(doors, door{m, s.Port})
				}
			}
		}
		h.mu.Unlock()
		var wg sync.WaitGroup
		slots := make(chan struct{}, 8)
		for _, d := range doors {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				open := h.st.knock(d.m.ID, d.port)
				h.mu.Lock()
				defer h.mu.Unlock()
				t := &d.m.told
				if !slices.ContainsFunc(t.list, func(s Service) bool { return s.Port == d.port }) {
					return
				}
				if t.tried == nil {
					t.tried, t.open = map[uint16]time.Time{}, map[uint16]bool{}
				}
				if was, before := t.open[d.port], !t.tried[d.port].IsZero(); was != open || !before {
					detail("services", "port %d of %s can be reached: %v", d.port, d.m.Name, open)
				}
				t.tried[d.port], t.open[d.port] = time.Now(), open
			})
		}
		wg.Wait()
	}
}

// knock opens a connection the way that programs on this computer do.
func (s *station) knock(id byte, port uint16) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	to := netip.AddrPortFrom(MeshIP(id), port).String()
	var c net.Conn
	var err error
	if s.net != nil {
		c, err = s.net.DialContext(ctx, "tcp", to)
	} else {
		c, err = (&net.Dialer{}).DialContext(ctx, "tcp", to)
	}
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// showsPages tells whether this computer looks for its pages.
func (d *daemon) showsPages() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hub != nil {
		return !d.conf.HideServices
	}
	return !d.set.HideServices
}

func (d *daemon) setServices(text string) error {
	if text != "on" && text != "off" {
		return errors.New("please say on or off")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.hub != nil:
		c := d.conf
		c.HideServices = text == "off"
		if err := d.save(c); err != nil {
			return err
		}
		poke(d.hub.pages.look)
	default:
		s := d.set
		s.HideServices = text == "off"
		if err := d.changeSettings(s); err != nil {
			return err
		}
		if d.node != nil {
			poke(d.node.pages.look)
		}
	}
	return nil
}
