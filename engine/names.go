package engine

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Every device has a name such as laptop.mesh. Computers get them through
// /etc/hosts, phones through the small DNS server in dns.go.
const nameSuffix = ".mesh"

type named struct {
	id   byte
	name string // from the invitation, unique
	host string // what the device calls itself
}

// nameTable gives each device its name, and also the one it calls itself where
// that is free. The hub can always be reached as hub.mesh too.
func nameTable(all []named) map[string]byte {
	out := map[string]byte{"hub": HubID}
	for _, d := range all {
		if goodName.MatchString(d.name) {
			out[d.name] = d.id
		}
	}
	count := map[string]int{}
	for _, d := range all {
		count[hostLabel(d.host)]++
	}
	for _, d := range all {
		h := hostLabel(d.host)
		if _, taken := out[h]; h != "" && !taken && count[h] == 1 {
			out[h] = d.id
		}
	}
	return out
}

// cleanName drops a name that no honest hub gives. It ends up in terminals and
// notifications.
func cleanName(s string) string {
	if !goodName.MatchString(s) {
		return ""
	}
	return s
}

// hostLabel turns "Anna's Phone" into annas-phone.
func hostLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '\'' || r == '’':
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	l := strings.Trim(b.String()[:min(b.Len(), 31)], "-")
	if !goodName.MatchString(l) {
		return ""
	}
	return l
}

func (n *node) names() map[string]byte {
	n.mu.Lock()
	defer n.mu.Unlock()
	all := []named{{HubID, n.st.HubName, n.st.HubAbout.Host}, {n.id, n.st.Name, n.about.Host}}
	for id, p := range n.peers {
		all = append(all, named{id, p.info.Name, p.info.About.Host})
	}
	return nameTable(all)
}

func (d *daemon) names() map[string]byte {
	d.mu.Lock()
	h, n, c := d.hub, d.node, d.conf
	d.mu.Unlock()
	switch {
	case h != nil:
		all := []named{{HubID, c.Name, d.about().Host}}
		for _, v := range c.Devices {
			if v.Until.IsZero() {
				all = append(all, named{v.ID, v.Name, v.About.Host})
			}
		}
		return nameTable(all)
	case n != nil:
		return n.names()
	}
	return nil
}

// hostsText has one line for each device, in the format of /etc/hosts.
func hostsText(names map[string]byte) string {
	by := map[byte][]string{}
	for n, id := range names {
		by[id] = append(by[id], n+nameSuffix)
	}
	var out strings.Builder
	for id := range 256 {
		if l := by[byte(id)]; l != nil {
			slices.Sort(l)
			fmt.Fprintf(&out, "%s %s\n", MeshIP(byte(id)), strings.Join(l, " "))
		}
	}
	return out.String()
}

// publishNames keeps the file up to date from which the root helper takes the
// names. The service itself may not write to /etc.
func (d *daemon) publishNames(path string) {
	for last := "-"; ; time.Sleep(time.Second) {
		t := hostsText(d.names())
		if t == last {
			continue
		}
		if err := os.WriteFile(path+".new", []byte(t), 0o644); err != nil {
			continue
		}
		if os.Chmod(path+".new", 0o644) == nil && os.Rename(path+".new", path) == nil { // despite our umask
			if writesHosts {
				// Not from the file: on Windows other users can write there.
				if err := applyHosts(strings.NewReader(t), HostsFile()); err != nil {
					log.Print("names: ", err)
					time.Sleep(10 * time.Second) // another program may hold the file
					continue
				}
			}
			last = t
		}
	}
}

const (
	hostsBegin = "# sovmesh begin, written by the program"
	hostsEnd   = "# sovmesh end"
)

var hostsLine = regexp.MustCompile(`^10\.77\.0\.[0-9]{1,3}( [a-z0-9][a-z0-9-]{0,30}\.mesh){1,4}$`)

// ApplyHosts copies the names from the file from into the hosts file. It runs as
// root and does not trust the source: only mesh addresses and .mesh names pass.
// Without from it removes the names.
func ApplyHosts(from, hosts string) error {
	if from == "" {
		return applyHosts(nil, hosts)
	}
	f, err := openNoFollow(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return applyHosts(f, hosts)
}

func applyHosts(from io.Reader, hosts string) error {
	var lines []string
	if from != nil {
		s := bufio.NewScanner(io.LimitReader(from, 64<<10))
		for s.Scan() {
			l := s.Text()
			if !hostsLine.MatchString(l) {
				return errors.New("unexpected line in the list of names")
			}
			if _, err := netip.ParseAddr(strings.Fields(l)[0]); err != nil {
				return err
			}
			lines = append(lines, l)
		}
		if err := s.Err(); err != nil {
			return err
		}
	}
	old, err := os.ReadFile(hosts)
	if err != nil {
		return err
	}
	// The project had another name first. Its block becomes ours.
	text := strings.NewReplacer("# homemesh begin,", "# sovmesh begin,", "# homemesh end", "# sovmesh end").Replace(string(old))
	if i := strings.Index(text, hostsBegin); i >= 0 {
		j := strings.Index(text[i:], hostsEnd)
		if j < 0 {
			return errors.New(hosts + " has a beginning of our part but no end, please check it")
		}
		text = text[:i] + strings.TrimPrefix(text[i+j+len(hostsEnd):], "\n")
	}
	if len(lines) > 0 {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += hostsBegin + "\n" + strings.Join(lines, "\n") + "\n" + hostsEnd + "\n"
	}
	if text == string(old) {
		return nil
	}
	// In place: the helper may write to this one file only, and containers that
	// share the file keep seeing it.
	f, err := os.OpenFile(hosts, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt([]byte(text), 0)
	if err == nil {
		err = f.Truncate(int64(len(text)))
	}
	return errors.Join(err, f.Sync(), f.Close())
}

func namesFile(socket string) string { return filepath.Join(filepath.Dir(socket), "hosts") }

// rename gives a device, or the hub itself, another name.
func (d *daemon) rename(old, name string) error {
	if !goodName.MatchString(name) || slices.Contains([]string{"all", "none", netInternet, netHome}, name) {
		return errors.New("a name has up to 31 small letters, digits and dashes")
	}
	d.mu.Lock()
	h, c := d.hub, d.conf
	d.mu.Unlock()
	if h == nil {
		return errors.New("only the hub can rename devices")
	}
	h.mu.Lock() // first, see the lock order in AGENTS.md
	defer h.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	c = d.conf
	isHub := old == "hub" || old == c.Name
	if name == "hub" && !isHub || name == c.Name && !isHub || slices.ContainsFunc(c.Devices, func(v Device) bool { return v.Name == name }) {
		return fmt.Errorf("the name %s is taken", name)
	}
	if isHub {
		c.Name = name
		if err := d.save(c); err != nil {
			return err
		}
		h.name = name
		return nil
	}
	c.Devices = slices.Clone(c.Devices)
	i := slices.IndexFunc(c.Devices, func(v Device) bool { return v.Name == old })
	if i < 0 {
		return fmt.Errorf("there is no device called %s", old)
	}
	if !c.Devices[i].Until.IsZero() {
		return errors.New("this device has not joined yet")
	}
	c.Devices[i].Name = name
	if err := d.save(c); err != nil {
		return err
	}
	if m := h.members[c.Devices[i].ID]; m != nil {
		m.Name = name
	}
	return nil
}
