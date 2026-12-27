package engine

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseKey(b byte) (ed25519.PrivateKey, string) {
	k := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, 32))
	return k, base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

func releaseOf(version, name string, content []byte) []byte {
	sum := sha256.Sum256(content)
	b, _ := json.Marshal(Release{version, map[string]ReleaseFile{name: {int64(len(content)), hex.EncodeToString(sum[:])}}})
	return b
}

func TestOnlySignedReleases(t *testing.T) {
	k, pub := releaseKey(1)
	other, pub2 := releaseKey(2)
	list := releaseOf("1.2.3", "a.zip", []byte("x"))
	good := SignRelease(k, list)
	if r, err := openRelease([]string{pub2, pub}, list, good+"\n"); err != nil || r.Version != "1.2.3" {
		t.Fatal(r, err)
	}
	plain := base64.StdEncoding.EncodeToString(ed25519.Sign(k, list))
	for name, c := range map[string]struct {
		keys []string
		list []byte
		sign string
	}{
		"another key":     {[]string{pub}, list, SignRelease(other, list)},
		"no key":          {nil, list, good},
		"a broken key":    {[]string{"AAAA"}, list, good},
		"no signature":    {[]string{pub}, list, ""},
		"changed":         {[]string{pub}, bytes.Replace(list, []byte("1.2.3"), []byte("1.2.4"), 1), good},
		"another purpose": {[]string{pub}, list, plain},
	} {
		if _, err := openRelease(c.keys, c.list, c.sign); err == nil {
			t.Error(name, "was accepted")
		}
	}
	for _, name := range []string{"../a", "a/b", `a\b`, ".x", ""} {
		l := releaseOf("1.2.3", name, []byte("x"))
		if _, err := openRelease([]string{pub}, l, SignRelease(k, l)); err == nil {
			t.Errorf("the name %q was accepted", name)
		}
	}
	l := releaseOf("new", "a", []byte("x"))
	if _, err := openRelease([]string{pub}, l, SignRelease(k, l)); err == nil {
		t.Error("no version")
	}
}

func TestFetchRelease(t *testing.T) {
	k, pub := releaseKey(1)
	content := bytes.Repeat([]byte("update"), 100000)
	list := releaseOf("1.2.3", "a.zip", content)
	served := map[string][]byte{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer s.Close()
	oldKeys, oldFrom := updateKeys, updateFrom
	defer func() { updateKeys, updateFrom = oldKeys, oldFrom }()
	updateKeys, updateFrom = pub, s.URL
	for _, at := range []string{"/latest/download/", "/download/v1.2.3/", "/download/v1.2.2/"} { // the last one is a lie
		served[at+ReleaseList], served[at+ReleaseSign] = list, []byte(SignRelease(k, list))
	}
	r, err := fetchRelease(t.Context(), s.Client(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fetchRelease(t.Context(), s.Client(), "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchRelease(t.Context(), s.Client(), "1.2.2"); err == nil || !strings.Contains(err.Error(), "got 1.2.3") {
		t.Fatal("took another version", err)
	}
	to := filepath.Join(t.TempDir(), "f")
	last := int64(0)
	served["/download/v1.2.3/a.zip"] = content
	if err := r.fetchFile(t.Context(), s.Client(), "a.zip", to, func(done, _ int64) { last = done }); err != nil || last != int64(len(content)) {
		t.Fatal(err, last)
	}
	if b, _ := os.ReadFile(to); !bytes.Equal(b, content) {
		t.Fatal("another content")
	}
	changed := bytes.Clone(content)
	changed[5]++
	for name, b := range map[string][]byte{"changed": changed, "short": content[1:], "long": append(bytes.Clone(content), 'x')} {
		served["/download/v1.2.3/a.zip"] = b
		if err := r.fetchFile(t.Context(), s.Client(), "a.zip", to, nil); err == nil {
			t.Error(name, "was accepted")
		}
		if _, err := os.Stat(to); err == nil {
			t.Error(name, "was left on the disk")
		}
	}
	if r.fetchFile(t.Context(), s.Client(), "b.zip", to, nil) == nil {
		t.Error("a file that is not in the list")
	}
}
