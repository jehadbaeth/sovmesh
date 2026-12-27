package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A page's own picture says faster than its name what it is. Only the
// computer with the page opens what it offers. It draws it anew in a small size,
// so that no phone ever has to open a file that some program there has made.

const (
	iconSize  = 96
	iconBytes = 512 << 10
	iconSide  = 1024 // larger ones are not worth the memory
	iconEvery = 6 * time.Hour
)

type icon struct {
	hash, name string
	png        []byte
	next       time.Time
}

var (
	linkTag  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	linkAttr = regexp.MustCompile(`(?is)\b(rel|href)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
)

// iconLinks lists where a page says its picture is, the best first.
func iconLinks(page []byte) []string {
	var big, small []string
	for _, tag := range linkTag.FindAll(page, 60) {
		var rel, href string
		for _, a := range linkAttr.FindAllSubmatch(tag, 8) {
			v := html.UnescapeString(string(a[2]) + string(a[3]) + string(a[4]))
			if strings.EqualFold(string(a[1]), "rel") {
				rel = strings.ToLower(v)
			} else {
				href = strings.TrimSpace(v)
			}
		}
		switch {
		case href == "" || strings.Contains(strings.ToLower(href), ".svg"): // we cannot draw those
		case strings.Contains(rel, "apple-touch-icon"):
			big = append(big, href)
		case rel == "icon" || rel == "shortcut icon":
			small = append(small, href)
		}
	}
	// Pages list their sizes from small to large more often than not.
	for i := len(small) - 1; i >= 0; i-- {
		big = append(big, small[i])
	}
	return append(big[:min(len(big), 4)], "/favicon.ico")
}

// fetchIcon takes the first picture that we can draw, only from the page's own address.
func fetchIcon(ctx context.Context, c *http.Client, page *url.URL, links []string) []byte {
	for _, l := range links {
		var b []byte
		if data, ok := strings.CutPrefix(l, "data:"); ok {
			kind, text, _ := strings.Cut(data, ",")
			if !strings.HasSuffix(kind, ";base64") || len(text) > iconBytes {
				continue
			}
			b, _ = base64.StdEncoding.DecodeString(text)
		} else {
			u, err := page.Parse(l)
			if err != nil || u.Host != page.Host || u.Scheme != page.Scheme {
				continue
			}
			r, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
			if err != nil {
				continue
			}
			r.Header.Set("User-Agent", "sovmesh")
			res, err := c.Do(r)
			if err != nil {
				continue
			}
			if res.StatusCode == http.StatusOK {
				b, _ = io.ReadAll(io.LimitReader(res.Body, iconBytes))
			}
			res.Body.Close()
		}
		if p, err := drawIcon(b); err == nil {
			return p
		}
	}
	return nil
}

func decodeIcon(b []byte) (image.Image, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width < 8 || c.Height < 8 || c.Width > iconSide || c.Height > iconSide {
		return nil, errors.New("not the size of an icon")
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	return m, err
}

// decodeICO reads the largest picture of the old format of Windows.
func decodeICO(b []byte) (image.Image, error) {
	bad := errors.New("not an icon")
	if len(b) < 6 || !bytes.Equal(b[:4], []byte{0, 0, 1, 0}) {
		return nil, bad
	}
	var best image.Image
	for i := range min(int(binary.LittleEndian.Uint16(b[4:])), 20) {
		e := 6 + 16*i
		if len(b) < e+16 {
			break
		}
		size, at := uint64(binary.LittleEndian.Uint32(b[e+8:])), uint64(binary.LittleEndian.Uint32(b[e+12:]))
		if at+size > uint64(len(b)) {
			continue
		}
		m, err := decodeIcon(b[at : at+size])
		if err != nil {
			m, err = decodeDIB(b[at : at+size])
		}
		if err == nil && (best == nil || m.Bounds().Dx() > best.Bounds().Dx()) {
			best = m
		}
	}
	if best == nil {
		return nil, bad
	}
	return best, nil
}

// decodeDIB reads the plain pictures in such a file, with 32 bits for each dot.
func decodeDIB(b []byte) (image.Image, error) {
	if len(b) < 40 || binary.LittleEndian.Uint32(b) != 40 || binary.LittleEndian.Uint16(b[14:]) != 32 || binary.LittleEndian.Uint32(b[16:]) != 0 {
		return nil, errors.New("a kind of picture we do not read")
	}
	w, h := int(int32(binary.LittleEndian.Uint32(b[4:]))), int(int32(binary.LittleEndian.Uint32(b[8:])))/2 // its mask counts too
	if w < 8 || h < 8 || w > 256 || h > 256 || len(b) < 40+w*h*4 {
		return nil, errors.New("not the size of an icon")
	}
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			p := b[40+((h-1-y)*w+x)*4:]
			m.SetNRGBA(x, y, color.NRGBA{R: p[2], G: p[1], B: p[0], A: p[3]})
		}
	}
	return m, nil
}

// drawIcon makes our own small picture out of a foreign one.
func drawIcon(b []byte) ([]byte, error) {
	m, err := decodeIcon(b)
	if err != nil {
		if m, err = decodeICO(b); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, shrink(m)); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink fits a picture into a square. Each dot is the mean of those it covers.
func shrink(m image.Image) image.Image {
	r := m.Bounds()
	side := max(r.Dx(), r.Dy())
	n := min(side, iconSize)
	left, top := r.Min.X-(side-r.Dx())/2, r.Min.Y-(side-r.Dy())/2
	out := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			var sum [4]uint64
			count := uint64(0)
			for v := top + y*side/n; v < top+(y+1)*side/n; v++ {
				for u := left + x*side/n; u < left+(x+1)*side/n; u++ {
					count++
					if (image.Point{X: u, Y: v}).In(r) {
						cr, cg, cb, ca := m.At(u, v).RGBA()
						sum[0], sum[1], sum[2], sum[3] = sum[0]+uint64(cr), sum[1]+uint64(cg), sum[2]+uint64(cb), sum[3]+uint64(ca)
					}
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(sum[0] / count >> 8), uint8(sum[1] / count >> 8), uint8(sum[2] / count >> 8), uint8(sum[3] / count >> 8)})
		}
	}
	return out
}

// iconOf returns the picture of a page that this device may reach.
func (h *hub) iconOf(l *limit, port uint16) []byte {
	for _, s := range h.servicesFor(l) {
		if s.Port == port && s.Icon != "" {
			return h.pages.picture(port)
		}
	}
	return nil
}

func (h *hub) serveIcon(w http.ResponseWriter, r *http.Request) {
	id, ok := asker(r)
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 10))
	port, bad := strconv.ParseUint(string(b), 10, 16)
	h.mu.Lock()
	m := h.members[id]
	var l *limit
	if m != nil {
		l = m.limit
	}
	h.mu.Unlock()
	if !ok || m == nil || err != nil || bad != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p := h.iconOf(l, uint16(port))
	if p == nil {
		http.Error(w, "there is no picture", http.StatusNotFound)
		return
	}
	_, _ = w.Write(p)
}

// ownIcon answers another device that asks this computer directly.
func (d *daemon) ownIcon(from byte, port uint16) []byte {
	d.mu.Lock()
	n := d.node
	d.mu.Unlock()
	if n == nil {
		return nil // the hub has serveIcon
	}
	n.mu.Lock()
	p := n.peers[from]
	may := from == HubID || p != nil && (p.info.Ports == nil || slices.ContainsFunc(p.info.Ports, func(r portRange) bool { return r[0] <= port && port <= r[1] }))
	n.mu.Unlock()
	if !may {
		return nil
	}
	return n.pages.picture(port)
}

// icon returns a page's picture as text, for the apps. Without an address the
// page is on the hub.
func (d *daemon) icon(port, address string) (string, error) {
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", errors.New("this is not a port")
	}
	id := byte(HubID)
	if address != "" {
		a, err := netip.ParseAddr(address)
		if err != nil || !a.Is4() || a != MeshIP(a.As4()[3]) {
			return "", errors.New("this is not an address of the mesh")
		}
		id = a.As4()[3]
	}
	d.mu.Lock()
	h, n := d.hub, d.node
	d.mu.Unlock()
	var b []byte
	switch {
	case h == nil && n == nil:
		return "", errors.New("this device is not connected to a mesh")
	case h != nil && id == HubID:
		b = h.iconOf(nil, uint16(p))
	case n != nil && id == n.id:
		b = n.pages.picture(uint16(p))
	case id == HubID:
		if b, err = n.askHub("/icon", []byte(strconv.Itoa(int(p)))); err != nil {
			return "", plain(err)
		}
	default:
		if b, err = d.iconFrom(id, uint16(p)); err != nil {
			return "", err
		}
	}
	if len(b) == 0 {
		return "", errors.New("there is no picture")
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// iconFrom asks another computer. It has drawn the picture itself, or so it says.
// We draw it once more, and an app opens only that.
func (d *daemon) iconFrom(id byte, port uint16) ([]byte, error) {
	c, _, _, _, err := d.fileClient(MeshIP(id).String())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:%d/icon?port=%d", MeshIP(id), ownPort, port), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.Do(r)
	if err != nil {
		return nil, errors.New("this computer does not answer")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, iconBytes))
	if err != nil || res.StatusCode != http.StatusOK {
		return nil, errors.New("there is no picture")
	}
	return drawIcon(b)
}

func newIcon(name string, b []byte) icon {
	i := icon{name: name, png: b, next: time.Now().Add(iconEvery)}
	if b != nil {
		sum := sha256.Sum256(b)
		i.hash = hex.EncodeToString(sum[:6])
	} else {
		i.next = time.Now().Add(iconEvery / 12) // perhaps the page was still starting
	}
	return i
}
