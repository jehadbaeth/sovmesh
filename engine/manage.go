package engine

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// The hub keeps the list of devices. Devices that it allows, called admins, may
// ask it to add, remove and rename others, with the PIN from pin.go. Only a person at the hub can give
// this right, so that a lost phone cannot pass it on.

// manage changes the list of devices, on the hub itself or by asking it.
func (d *daemon) manage(op, text, pin string) (string, error) {
	d.mu.Lock()
	h, n := d.hub, d.node
	d.mu.Unlock()
	switch {
	case h != nil:
		return d.manageHere(op, text)
	case n != nil:
		return n.manage(op, text, pin)
	}
	return "", errors.New("this works only while the device is in a mesh and switched on")
}

func (d *daemon) manageHere(op, text string) (string, error) {
	d.managing.Lock() // several devices may ask at once
	defer d.managing.Unlock()
	switch op {
	case "add":
		return d.add(text)
	case "remove":
		return "", d.remove(text)
	case "rename":
		p := strings.Fields(text)
		if len(p) != 2 {
			return "", errors.New("please give the old and the new name")
		}
		return "", d.rename(p[0], p[1])
	case "share":
		return "", d.setShare(text)
	case "access":
		return "", d.setAccess(text)
	}
	return "", errors.New("unknown request")
}

// serveManage answers admins. WireGuard has checked who asks.
func (h *hub) serveManage(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	a, err := netip.ParseAddr(host)
	if err != nil || !a.Is4() || a != ctlIP(a.As4()[3]) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	op, text := r.PathValue("op"), strings.TrimSpace(string(b))
	var name string
	var admin bool
	h.mu.Lock()
	if m := h.members[a.As4()[3]]; m != nil {
		name, admin = m.Name, m.admin
	}
	h.mu.Unlock()
	switch {
	case name == "" || !admin || h.manage == nil:
		http.Error(w, fmt.Sprintf("this device may not manage the mesh yet. Allow it once on the hub: sudo mesh admin %s", name), http.StatusForbidden)
		return
	case op == "remove" && text == name:
		http.Error(w, "a device cannot remove itself, please use leave", http.StatusConflict)
		return
	}
	if err := h.checkPin(a.As4()[3], r.Header.Get(pinHeader)); err != nil {
		log.Printf("%s may not %s: %v", name, op, err)
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	out, err := h.manage(op, text)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	log.Printf("%s has asked for: %s %q", name, op, text)
	_, _ = io.WriteString(w, out)
}

func (n *node) manage(op, text, pin string) (string, error) {
	r, err := http.NewRequest(http.MethodPost, "http://"+ctlIP(HubID).String()+"/manage/"+op, strings.NewReader(text))
	if err != nil {
		return "", err
	}
	r.Header.Set(pinHeader, pin)
	res, err := n.hubClient(12 * time.Second).Do(r)
	if err != nil {
		return "", errors.New("the computer at home does not answer, please try again")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	switch {
	case res.StatusCode == http.StatusNotFound:
		return "", errors.New("the computer at home needs a newer version of sovmesh for this")
	case res.StatusCode != http.StatusOK:
		return "", errors.New(strings.TrimSpace(string(b)))
	}
	return string(b), err
}

// setAdmin gives a device the right to manage the mesh, or takes it back.
func (d *daemon) setAdmin(name string, yes bool) error {
	d.mu.Lock()
	h := d.hub
	d.mu.Unlock()
	if h == nil {
		return errors.New("this right can only be given on the hub")
	}
	h.mu.Lock() // first, see the lock order in AGENTS.md
	defer h.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	c := d.conf
	c.Devices = slices.Clone(c.Devices)
	i := slices.IndexFunc(c.Devices, func(v Device) bool { return v.Name == name })
	if i < 0 {
		return fmt.Errorf("there is no device called %s", name)
	}
	if !c.Devices[i].Until.IsZero() {
		return errors.New("this device has not joined yet")
	}
	if yes && (c.Devices[i].Limit != nil || !c.Devices[i].Ends.IsZero()) {
		return fmt.Errorf("%s may not reach everything. Lift that first: sudo mesh access %s all", name, name)
	}
	c.Devices[i].Admin, c.Devices[i].Wrong, c.Devices[i].Locked = yes, 0, time.Time{}
	if err := d.save(c); err != nil {
		return err
	}
	if m := h.members[c.Devices[i].ID]; m != nil {
		m.admin = yes
	}
	return nil
}
