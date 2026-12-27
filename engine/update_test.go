package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// releases is a server with some versions. The last one is the newest.
func releases(t *testing.T, versions ...string) map[string][]byte {
	key, pub := releaseKey(7)
	files := map[string][]byte{}
	for i, v := range versions {
		c := []byte("program " + v)
		sum := sha256.Sum256(c)
		list, _ := json.Marshal(Release{v, map[string]ReleaseFile{"f-" + v: {int64(len(c)), hex.EncodeToString(sum[:])}}})
		for _, at := range []string{"/download/v" + v + "/", "/latest/download/"} {
			if at[1] == 'l' && i < len(versions)-1 {
				continue
			}
			files[at+ReleaseList], files[at+ReleaseSign], files[at+"f-"+v] = list, []byte(SignRelease(key, list)), c
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[r.URL.Path]; ok {
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	k, f := updateKeys, updateFrom
	updateKeys, updateFrom = pub, s.URL
	t.Cleanup(func() { s.Close(); updateKeys, updateFrom = k, f })
	return files
}

// computer is one where versions can be installed. Those in bad do not work.
func computer(t *testing.T, version string, bad map[string]Status) (Installer, *string, *[]string) {
	dir, now, done := t.TempDir(), version, []string{}
	return Installer{
		Dir: filepath.Join(dir, "files"), State: filepath.Join(dir, "state.json"), running: version, Patient: 100 * time.Millisecond, Log: t.Logf,
		File: func(v string) string { return "f-" + v },
		Install: func(file string) error {
			b, err := os.ReadFile(file)
			now = strings.TrimPrefix(string(b), "program ")
			done = append(done, now)
			return err
		},
		Status: func() (*Status, error) {
			if s, ok := bad[now]; ok {
				if s.Role == "" {
					return nil, errors.New("no answer")
				}
				s.Me.Version = now
				return &s, nil
			}
			return &Status{Role: "device", HubOK: true, Me: About{Version: now}}, nil
		},
	}, &now, &done
}

func TestUpdate(t *testing.T) {
	releases(t, "1.0.0", "1.1.0")
	i, now, _ := computer(t, "1.0.0", nil)
	if err := i.Run(t.Context()); err != nil || *now != "1.1.0" {
		t.Fatal(*now, err)
	}
	if s := readUpdateState(i.State); s.Step != "" || s.Failed != "" || s.Why != "" {
		t.Error("state", s)
	}
	if left, _ := os.ReadDir(i.Dir); len(left) != 0 {
		t.Error("files are left", left)
	}
	i.running = "1.1.0"
	if err := i.Run(t.Context()); err != nil {
		t.Error("nothing to do", err)
	}
}

func TestUpdateGoesBack(t *testing.T) {
	releases(t, "1.0.0", "1.1.0")
	for name, bad := range map[string]Status{
		"it does not start":  {},
		"it lost the mesh":   {Role: "none"},
		"it lost the home":   {Role: "device"},
		"it has a problem":   {Role: "device", HubOK: true, Problem: "no network card"},
		"it is never ready":  {Role: "device", HubOK: true, Starting: true},
		"it switched us off": {Role: "device", HubOK: true, Off: true},
	} {
		i, now, done := computer(t, "1.0.0", map[string]Status{"1.1.0": bad})
		if err := i.Run(t.Context()); err == nil || *now != "1.0.0" || len(*done) != 2 {
			t.Error(name, *now, *done, err)
		}
		if s := readUpdateState(i.State); s.Failed != "1.1.0" || s.Why == "" || s.Step != "" {
			t.Error(name, "state", s)
		}
		if soft := readUpdateState(i.State).Again != 0; soft != (name == "it lost the home") {
			t.Error(name, "tried again by itself:", soft)
		}
		// A network error later must not make it forget that.
		from := updateFrom
		updateFrom = "http://127.0.0.1:1"
		_ = i.Run(t.Context())
		updateFrom = from
		if s := readUpdateState(i.State); s.Failed != "1.1.0" {
			t.Error(name, "forgotten", s)
		}
	}
}

func TestUpdateChangesNothingWithoutGoodFiles(t *testing.T) {
	for name, spoil := range map[string]func(map[string][]byte){
		"a changed program":     func(f map[string][]byte) { f["/download/v1.1.0/f-1.1.0"] = []byte("program 6.6.6") },
		"a changed old program": func(f map[string][]byte) { f["/download/v1.0.0/f-1.0.0"] = []byte("program 6.6.6") },
		"no way back":           func(f map[string][]byte) { delete(f, "/download/v1.0.0/"+ReleaseList) },
		"a changed list":        func(f map[string][]byte) { f["/latest/download/"+ReleaseList] = []byte(`{"version":"9.9.9"}`) },
		"no signature":          func(f map[string][]byte) { delete(f, "/latest/download/"+ReleaseSign) },
		"the old list as the new": func(f map[string][]byte) {
			f["/latest/download/"+ReleaseList], f["/latest/download/"+ReleaseSign] = f["/download/v1.0.0/"+ReleaseList], f["/download/v1.0.0/"+ReleaseSign]
		},
	} {
		spoil(releases(t, "1.0.0", "1.1.0"))
		i, now, done := computer(t, "1.0.0", nil)
		err := i.Run(t.Context())
		if *now != "1.0.0" || len(*done) != 0 || err == nil && !strings.HasPrefix(name, "the old list") {
			t.Error(name, *now, *done, err)
		}
	}
}

func TestUpdateSettings(t *testing.T) {
	releases(t, "99.0.0")
	d := newDaemon(t)
	if u := d.updates(); u.Mode != "tell" || u.Version != "" {
		t.Error("start", u)
	}
	if err := d.setUpdates("sometimes"); err == nil {
		t.Error("a wrong word was accepted")
	}
	if err := d.setUpdates("check"); err != nil || d.updates().Version != "99.0.0" {
		t.Error("check", err, d.updates())
	}
	if err := d.setUpdates("off"); err != nil || d.updates().Version != "" {
		t.Error("off", err, d.updates())
	}
	again := &daemon{dir: d.dir}
	if err := again.loadSettings(); err != nil || again.updates().Mode != "off" {
		t.Error("not kept", err)
	}
}

func TestFetchUpdateInAnApp(t *testing.T) {
	files := releases(t, "99.0.0")
	c := NewClient(t.TempDir(), System{})
	name := func(v string) string { return "f-" + v }
	p, err := c.FetchUpdate(name)
	if b, _ := os.ReadFile(p); err != nil || string(b) != "program 99.0.0" {
		t.Fatal(p, err)
	}
	files["/download/v99.0.0/f-99.0.0"] = []byte("program 66.0.0")
	p, err = c.FetchUpdate(name)
	if _, e := os.Stat(p); err == nil || e == nil {
		t.Error("a changed file was accepted")
	}
	if u := c.d.updates(); u.Step != "" {
		t.Error("it still runs", u)
	}
}

// Two at once: the second one must not exchange the file of the first.
func TestOneUpdateAtATime(t *testing.T) {
	releases(t, "1.0.0", "1.1.0")
	i, now, done := computer(t, "1.0.0", nil)
	unlock, err := lockFile(i.State + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if err := i.Run(t.Context()); err == nil || len(*done) != 0 {
		t.Error("a second update ran", *done, err)
	}
	unlock()
	if err := i.Run(t.Context()); err != nil || *now != "1.1.0" {
		t.Error("not free again", err)
	}
}

func TestStalledDownloadEnds(t *testing.T) {
	k, pub := releaseKey(7)
	list := releaseOf("99.0.0", "f", []byte("0123456789"))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case ReleaseList:
			_, _ = w.Write(list)
		case ReleaseSign:
			_, _ = w.Write([]byte(SignRelease(k, list)))
		default:
			w.Header().Set("Content-Length", "10")
			_, _ = w.Write([]byte("0123"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer s.Close()
	defer func(k, f string, w time.Duration) { updateKeys, updateFrom, stalled = k, f, w }(updateKeys, updateFrom, stalled)
	updateKeys, updateFrom, stalled = pub, s.URL, 200*time.Millisecond
	c := NewClient(t.TempDir(), System{})
	for range 2 { // and the next try is possible
		if _, err := c.FetchUpdate(func(string) string { return "f" }); err == nil || !strings.Contains(err.Error(), "stopped in the middle") {
			t.Error(err)
		}
	}
}

func TestAnOldListIsNoticed(t *testing.T) {
	d := newDaemon(t)
	t.Run("new", func(t *testing.T) { releases(t, "99.0.0", "99.1.0"); _ = d.lookForUpdate() })
	t.Run("old", func(t *testing.T) {
		releases(t, "99.0.0")
		if err := d.lookForUpdate(); err == nil || d.updates().Error == "" {
			t.Error("nobody noticed", err)
		}
	})
}

func TestAProblemFromBeforeDoesNotCount(t *testing.T) {
	releases(t, "1.0.0", "1.1.0")
	ill := Status{Role: "device", Problem: "no network card"}
	i, now, _ := computer(t, "1.0.0", map[string]Status{"1.0.0": ill, "1.1.0": ill})
	if err := i.Run(t.Context()); err != nil || *now != "1.1.0" {
		t.Error(*now, err)
	}
}

// On Windows a reader and a writer get into each other's way.
func TestTheStateIsNeverEmptyWhileItChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := writeOpen(path, UpdateState{Step: "installing", Time: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	stop, wait, empty := make(chan struct{}), sync.WaitGroup{}, atomic.Int64{}
	for range 2 {
		wait.Go(func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(100 * time.Microsecond):
				}
				if readUpdateState(path).Step == "" {
					empty.Add(1)
				}
			}
		})
	}
	lost := 0
	for i := range 1000 {
		if writeOpen(path, UpdateState{Step: "installing", Done: i, Time: time.Now().Unix()}) != nil {
			lost++
		}
	}
	close(stop)
	wait.Wait()
	if lost > 0 || empty.Load() > 0 {
		t.Errorf("%d of 1000 changes were lost, and the state was empty %d times", lost, empty.Load())
	}
}
