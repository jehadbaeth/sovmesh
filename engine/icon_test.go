package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
)

func picture(w, h int, c color.Color) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		m.Set(i%w, i/w, c)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

func ico(parts ...[]byte) []byte {
	b := []byte{0, 0, 1, 0, byte(len(parts)), 0}
	at := 6 + 16*len(parts)
	for _, p := range parts {
		b = append(b, make([]byte, 8)...)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(p)))
		b = binary.LittleEndian.AppendUint32(b, uint32(at))
		at += len(p)
	}
	return append(b, bytes.Join(parts, nil)...)
}

func dib(w, h int, dot [4]byte) []byte {
	b := make([]byte, 40)
	binary.LittleEndian.PutUint32(b, 40)
	binary.LittleEndian.PutUint32(b[4:], uint32(w))
	binary.LittleEndian.PutUint32(b[8:], uint32(2*h))
	binary.LittleEndian.PutUint16(b[14:], 32)
	return append(b, bytes.Repeat(dot[:], w*h)...)
}

func TestIconLinks(t *testing.T) {
	got := iconLinks([]byte(`<LINK rel="icon" href="/small.png"><link href='/big.png?a=1&amp;b=2' rel='apple-touch-icon'>
		<link rel=icon href=/other.png><link rel="icon" href="/x.svg"><link rel="stylesheet" href="/a.css"><link rel="mask-icon" href="/m.png">`))
	if want := []string{"/big.png?a=1&b=2", "/other.png", "/small.png", "/favicon.ico"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestDrawIcon(t *testing.T) {
	red := color.NRGBA{255, 0, 0, 255}
	for name, c := range map[string]struct {
		in   []byte
		side int
	}{
		"large":     {picture(300, 200, red), 96},
		"small":     {picture(32, 32, red), 32},
		"ico":       {ico(picture(16, 16, color.White), picture(48, 48, red)), 48},
		"plain ico": {ico(dib(32, 32, [4]byte{0, 0, 255, 255})), 32},
	} {
		b, err := drawIcon(c.in)
		if err != nil {
			t.Fatal(name, err)
		}
		m, err := png.Decode(bytes.NewReader(b))
		if err != nil || m.Bounds().Dx() != c.side || m.Bounds().Dy() != c.side {
			t.Fatal(name, m.Bounds(), err)
		}
		if r, g, _, a := m.At(c.side/2, c.side/2).RGBA(); r != 0xffff || g != 0 || a != 0xffff {
			t.Error(name, "has another colour")
		}
	}
	for name, b := range map[string][]byte{"nothing": nil, "huge": picture(1025, 8, red), "tiny": picture(1, 1, red), "text": []byte("<html>"), "cut ico": ico(picture(16, 16, red))[:60]} {
		if _, err := drawIcon(b); err == nil {
			t.Error(name, "was drawn")
		}
	}
}

func FuzzDrawIcon(f *testing.F) {
	f.Add(picture(16, 16, color.White))
	f.Add(ico(picture(16, 16, color.White)))
	f.Add(ico(dib(16, 16, [4]byte{1, 2, 3, 4})))
	f.Fuzz(func(_ *testing.T, b []byte) { _, _ = drawIcon(b) })
}

func TestFetchIcon(t *testing.T) {
	asked := []string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		if r.URL.Path == "/a/good.png" {
			_, _ = w.Write(picture(16, 16, color.White))
			return
		}
		http.NotFound(w, r)
	}))
	defer s.Close()
	page, _ := url.Parse(s.URL + "/a/index.html")
	if fetchIcon(t.Context(), s.Client(), page, []string{"http://192.0.2.1/x.png", "missing.png", "good.png", "never.png"}) == nil {
		t.Fatal("no picture")
	}
	if !slices.Equal(asked, []string{"/a/missing.png", "/a/good.png"}) {
		t.Fatal(asked)
	}
	if fetchIcon(t.Context(), s.Client(), page, []string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(picture(16, 16, color.White))}) == nil {
		t.Fatal("not taken out of the page")
	}
}

func TestIconOnlyForThoseWhoMayOpenThePage(t *testing.T) {
	i := newIcon("b", []byte("x"))
	h := &hub{pages: &pages{found: []Service{{Port: 8096, Name: "b", Icon: i.hash}}, icons: map[uint16]icon{8096: i}}}
	may := &limit{To: []grant{{ID: HubID, Ports: []portRange{{8000, 9000}}}}}
	if h.iconOf(nil, 8096) == nil || h.iconOf(may, 8096) == nil || h.iconOf(&limit{}, 8096) != nil || h.iconOf(nil, 80) != nil {
		t.Fatal("wrong device or port")
	}
}

func TestTidyTitle(t *testing.T) {
	for in, want := range map[string]string{
		"\n Login -  PriceBuddy ": "PriceBuddy", "Paperless-ngx sign in": "Paperless-ngx", "Media | Log in": "Media", "Login": "Login",
		"Blogin": "Blogin", "Sign in: Files": "Files", "Home - Page": "Home - Page",
	} {
		if got := tidyTitle(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}
