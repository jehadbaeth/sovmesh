package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The hub looks for web pages on itself, so that a person finds them without
// typing a port. It only knocks on its own address, and tells its devices about
// a page only if they may reach it.

// Service is a web page on the hub.
type Service struct {
	Port uint16 `json:"port"`
	Name string `json:"name"`
	TLS  bool   `json:"tls,omitempty"`
	Icon string `json:"icon,omitempty"` // changes with the picture, see icon.go
}

const servicesEvery = time.Minute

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

// Ports that are never web pages for people. Knocking there only fills logs.
var notWeb = []uint16{21, 22, 25, 53, 110, 111, 139, 143, 445, 465, 587, 631, 873, 993, 995, 2049, 3306, 5355, 5432, 6379, 11211, 27017, ownPort}

// commonPorts are tried where the system does not tell which ports are open.
var commonPorts = []uint16{80, 81, 443, 3000, 3001, 3010, 5000, 5001, 5055, 5601, 6767, 7878, 8000, 8006, 8080, 8081, 8083, 8088, 8089, 8090, 8096, 8112, 8123, 8181, 8200, 8384, 8443, 8686, 8787, 8888, 8920, 8989, 9000, 9090, 9091, 9443, 9696, 10000, 19999, 32400}

// listening reads the open TCP ports that a mesh address can reach.
func listening(me netip.Addr) []uint16 {
	if runtime.GOOS != "linux" {
		return commonPorts
	}
	var out []uint16
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, _ := os.ReadFile(f)
		out = append(out, parseListening(string(b), me)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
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

// findServices asks every open port for a page. The pictures known from last
// time are not fetched again each minute.
func findServices(ctx context.Context, me netip.Addr, known map[uint16]icon) ([]Service, map[uint16]icon) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	out, icons := []Service{}, map[uint16]icon{}
	slots := make(chan struct{}, 8)
	ports := slices.DeleteFunc(listening(me), func(p uint16) bool { return slices.Contains(notWeb, p) })
	for _, p := range ports[:min(len(ports), 100)] {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			for _, tls := range []bool{false, true} {
				if name, picture, ok := look(ctx, me, p, tls); ok {
					i := known[p]
					if i.name != name || time.Now().After(i.next) {
						i = newIcon(name, picture())
					}
					mu.Lock()
					out = append(out, Service{p, name, tls, i.hash})
					icons[p] = i
					mu.Unlock()
					return
				}
			}
		})
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b Service) int { return int(a.Port) - int(b.Port) })
	return out[:min(len(out), 40)], icons
}

// look returns the title of a page, and a way to get its picture.
func look(ctx context.Context, me netip.Addr, port uint16, secure bool) (string, func() []byte, bool) {
	at := netip.AddrPortFrom(me, port).String()
	c := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, // our own computer, and only a title
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { // wherever a page wants to send us
			return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", at)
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

func (h *hub) servicesLoop(wanted func() bool) {
	for {
		found, icons := []Service{}, map[uint16]icon{}
		if wanted() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			h.mu.Lock()
			known := h.icons
			h.mu.Unlock()
			found, icons = findServices(ctx, MeshIP(HubID), known)
			cancel()
		}
		h.mu.Lock()
		if !slices.Equal(found, h.services) {
			detail("services", "pages on this computer: %v", found)
		}
		h.services, h.icons = found, icons
		h.mu.Unlock()
		select {
		case <-h.st.done:
			return
		case <-h.look:
		case <-time.After(servicesEvery):
		}
	}
}

// servicesFor leaves out what a limited device cannot open.
func (h *hub) servicesFor(l *limit) []Service {
	if l == nil {
		return h.services
	}
	return slices.DeleteFunc(slices.Clone(h.services), func(s Service) bool {
		return !slices.ContainsFunc(l.ports(HubID), func(p portRange) bool { return p[0] <= s.Port && s.Port <= p[1] })
	})
}

func (d *daemon) setServices(text string) error {
	if text != "on" && text != "off" {
		return errors.New("please say on or off")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hub == nil {
		return errors.New("only the hub looks for its web pages")
	}
	c := d.conf
	c.HideServices = text == "off"
	if err := d.save(c); err != nil {
		return err
	}
	poke(d.hub.look)
	return nil
}
