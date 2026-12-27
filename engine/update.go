package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Updates. The service only looks whether there is a newer version. Installing
// needs all rights of the system, which the service does not have on Linux. So a
// second program does it, "mesh apply-update". The service can wake it up, but
// tells it nothing: it finds out by itself what is new, and believes only the
// signature of the project.

const (
	updatesOff     = "off"
	updatesTell    = "tell"
	updatesInstall = "install"
	updateEvery    = 24 * time.Hour
	updateRetry    = 2 * time.Hour
	updateAgain    = 3 * 24 * time.Hour // when only the connection was missing
)

// Updates is what a UI shows about it.
type Updates struct {
	Mode    string `json:"mode"`              // off, tell or install
	Version string `json:"version,omitempty"` // that can be installed
	Checked int64  `json:"checked,omitempty"` // when we last asked, Unix seconds
	Error   string `json:"error,omitempty"`   // of asking
	Can     bool   `json:"can,omitempty"`     // it can be installed from here
	UpdateState
}

// UpdateState is what the installing program leaves for everybody to read.
type UpdateState struct {
	Step   string `json:"step,omitempty"`   // what happens now, empty if nothing does
	Done   int    `json:"done,omitempty"`   // percent of the download
	Failed string `json:"failed,omitempty"` // a version that did not work here
	Why    string `json:"why,omitempty"`
	Time   int64  `json:"time,omitempty"`
	Again  int64  `json:"again,omitempty"` // from then on it may be tried again by itself, 0: never
}

const updateFor = 20 * time.Minute // a step that is older has died

func readUpdateState(path string) (s UpdateState) {
	var b []byte
	err := patiently(func() (err error) {
		if b, err = os.ReadFile(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Windows may have taken the old one away while the new one still waits, see writeOpen.
		if next, e := os.Stat(path + ".new"); e == nil && time.Since(next.ModTime()) < 10*time.Second {
			return errors.New("it is being replaced")
		}
		b, err = os.ReadFile(path) // it may have come between the two looks
		return err
	})
	if err != nil || json.Unmarshal(b, &s) != nil {
		return UpdateState{}
	}
	if s.Step != "" && time.Since(time.Unix(s.Time, 0)) > updateFor {
		s.Step, s.Why = "", cmp.Or(s.Why, "the update has stopped in the middle, please try it again")
	}
	return s
}

// patiently tries again for a moment. Windows refuses to read a file while it is
// being replaced, and to replace it while somebody reads it.
func patiently(do func() error) error {
	end := time.Now().Add(2 * time.Second)
	for {
		err := do()
		if err == nil || errors.Is(err, os.ErrNotExist) || time.Now().After(end) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type updater struct {
	found   string // the newest version
	checked time.Time
	err     string
	now     chan struct{}
	begin   sync.Mutex  // from looking whether one runs until it does
	state   UpdateState // inside of an app, which has no installing program
}

func (d *daemon) updates() *Updates {
	var stored UpdateState
	if updateStateFile != "" {
		stored = readUpdateState(updateStateFile) // may wait, so not while holding the lock
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	u := &Updates{Mode: cmp.Or(d.set.Updates, updatesTell), Error: d.update.err, Can: canUpdate(), UpdateState: d.update.state}
	if updateStateFile != "" {
		u.UpdateState = stored
	}
	if newer(d.update.found, Version) {
		u.Version = d.update.found
	}
	if !d.update.checked.IsZero() {
		u.Checked = d.update.checked.Unix()
	}
	return u
}

func (d *daemon) setUpdates(text string) error {
	switch text {
	case updatesOff, updatesTell, updatesInstall:
		d.mu.Lock()
		s := d.set
		s.Updates = text
		err := d.changeSettings(s)
		if text == updatesOff {
			d.update.found, d.update.err = "", ""
		}
		d.mu.Unlock()
		if err == nil && text != updatesOff {
			poke(d.update.now)
		}
		return err
	case "check":
		return d.lookForUpdate()
	case "now":
		d.update.begin.Lock()
		defer d.update.begin.Unlock()
		u := d.updates()
		switch {
		case !u.Can:
			return fmt.Errorf("this installation cannot update itself. Get the new version from %s", updateFrom)
		case u.Step != "":
			return errors.New("an update is already running")
		}
		if err := d.lookForUpdate(); err != nil {
			return err
		}
		if d.updates().Version == "" {
			return errors.New("this is already the newest version")
		}
		return startUpdate(true)
	}
	return errors.New("please say off, tell, install, check or now")
}

func (d *daemon) lookForUpdate() error {
	r, err := fetchRelease(context.Background(), http.DefaultClient, "")
	d.mu.Lock()
	defer d.mu.Unlock()
	d.update.checked, d.update.err = time.Now(), ""
	if err != nil {
		d.update.err = fmt.Sprintf("no answer about updates: %v", err)
		return errors.New(d.update.err)
	}
	// Whoever controls the server could offer an old list, to keep something from us.
	if newer(d.set.SeenVersion, r.Version) {
		d.update.err = fmt.Sprintf("the newest version is said to be %s, but there was %s before", r.Version, d.set.SeenVersion)
		return errors.New(d.update.err)
	}
	if s := d.set; r.Version != s.SeenVersion {
		s.SeenVersion = r.Version
		if err := d.changeSettings(s); err != nil {
			return err
		}
	}
	d.update.found = r.Version
	return nil
}

// updateLoop asks once a day. Not all devices at the same moment, and not while
// the computer starts.
func (d *daemon) updateLoop() {
	wait := 2*time.Minute + rand.N(10*time.Minute)
	for {
		select {
		case <-d.update.now:
		case <-time.After(wait):
		}
		d.mu.Lock()
		mode := cmp.Or(d.set.Updates, updatesTell)
		d.mu.Unlock()
		if mode == updatesOff {
			wait = updateEvery
			continue
		}
		if err := d.lookForUpdate(); err != nil {
			detail("update", "%v", err)
			wait = updateRetry
			continue
		}
		wait = updateEvery + rand.N(time.Hour)
		if u := d.updates(); mode == updatesInstall && u.Version != "" && u.Can && u.Step == "" && (u.Failed != u.Version || u.Again != 0 && time.Now().Unix() > u.Again) {
			log.Printf("version %s is there, installing it", u.Version)
			d.update.begin.Lock()
			err := startUpdate(false)
			d.update.begin.Unlock()
			if err != nil {
				log.Print("the update does not start: ", err)
			}
		}
	}
}

// Installer is what differs between the systems.
type Installer struct {
	Dir     string                        // only for the administrator
	State   string                        // file that everybody may read
	File    func(version string) string   // the file of a release for this computer
	Install func(file string) error       // also an older version over a newer one
	Status  func() (*Status, error)       // of the service that runs now
	Client  *http.Client                  // nil: the usual one
	Patient time.Duration                 // how long a new version may take until it works
	Log     func(format string, v ...any) // for people
	running string                        // the version before, for tests
}

// These are no fault of the new version, so it may be tried again by itself.
var (
	errNoHome = errors.New("no connection to the home")
	ErrBusy   = errors.New("another program has files of sovmesh open, a restart of the computer helps")
)

// Run installs the newest version. If that does not work here, the old one comes
// back. Its file is fetched before anything changes, because afterwards there
// may be no way to the internet.
func (i Installer) Run(ctx context.Context) error {
	i.running = cmp.Or(i.running, Version)
	c := i.Client
	if c == nil {
		c = http.DefaultClient
	}
	// Two at once could exchange each other's files after they were checked.
	if err := os.MkdirAll(filepath.Dir(i.State), 0o755); err != nil {
		return err
	}
	unlock, err := lockFile(i.State + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	state := readUpdateState(i.State)
	tell := func(step string, done int) {
		state.Step, state.Done, state.Time = step, done, time.Now().Unix()
		if err := writeOpen(i.State, state); err != nil {
			i.Log("the state cannot be stored: %v", err)
		}
	}
	fail := func(version string, err error) error {
		if state.Why = err.Error(); version != "" { // or it would forget which one has failed before
			state.Failed, state.Again = version, 0
			if errors.Is(err, errNoHome) || errors.Is(err, ErrBusy) {
				state.Again = time.Now().Add(updateAgain).Unix()
			}
		}
		tell("", 0)
		return err
	}
	state.Why = ""
	tell("looking for the newest version", 0)
	now, err := fetchRelease(ctx, c, "")
	if err != nil {
		return fail("", err)
	}
	if !newer(now.Version, i.running) {
		state.Failed = ""
		tell("", 0)
		i.Log("version %s is the newest one", i.running)
		return nil
	}
	before, err := fetchRelease(ctx, c, i.running)
	if err != nil {
		return fail("", fmt.Errorf("without version %s there would be no way back: %w", i.running, err))
	}
	was, err := i.Status()
	if err != nil {
		return fail("", fmt.Errorf("the service does not answer: %w", err))
	}
	if err := errors.Join(os.RemoveAll(i.Dir), os.MkdirAll(i.Dir, 0o700)); err != nil {
		return fail("", err)
	}
	defer os.RemoveAll(i.Dir)
	files := []string{}
	for n, r := range []Release{before, now} {
		name := i.File(r.Version)
		to, last := filepath.Join(i.Dir, name), -1
		files = append(files, to)
		if err := r.fetchFile(ctx, c, name, to, func(done, all int64) {
			if p := (n*100 + int(done*100/max(1, all))) / 2; p/5 != last/5 || last < 0 || time.Now().Unix()-state.Time > 60 {
				last = p
				tell("downloading", p)
			}
		}); err != nil {
			return fail("", err)
		}
	}
	i.Log("installing version %s", now.Version)
	tell("installing", 100)
	err = i.Install(files[1])
	if err == nil {
		tell("checking", 100)
		err = i.works(ctx, now.Version, was)
	}
	if err == nil {
		state = UpdateState{}
		tell("", 0)
		i.Log("version %s works", now.Version)
		return nil
	}
	i.Log("version %s does not work here (%v), going back to %s", now.Version, err, i.running)
	tell(fmt.Sprintf("going back to version %s", i.running), 100)
	// The first try may have changed nothing, then only the second answer counts.
	back := i.Install(files[0])
	if e := i.works(ctx, i.running, was); e != nil {
		e = errors.Join(back, e)
		return fail(now.Version, fmt.Errorf("version %s does not work here (%w), and going back failed: %w", now.Version, err, e))
	}
	return fail(now.Version, fmt.Errorf("version %s does not work here, so version %s is back: %w", now.Version, i.running, err))
}

// works waits until the service does what it did before.
func (i Installer) works(ctx context.Context, version string, was *Status) error {
	end, why := time.Now().Add(i.Patient), errors.New("the service does not answer")
	for time.Now().Before(end) {
		s, err := i.Status()
		switch {
		case err != nil:
			why = err
		case s.Me.Version != version:
			why = fmt.Errorf("version %s still runs", s.Me.Version)
		case s.Role != was.Role || s.Off != was.Off:
			why = errors.New("the computer has lost its place in the mesh")
		case s.Starting:
			why = errors.New("the network is not ready")
		case s.Problem != "" && was.Problem == "": // one from before is no fault of the new version
			why = errors.New(s.Problem)
		case was.HubOK && !s.HubOK:
			why = errNoHome
		default:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(time.Second, i.Patient/10)):
		}
	}
	return why
}

// writeOpen stores something that everybody may read.
func writeOpen(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", b, 0o644); err != nil {
		return err
	}
	return errors.Join(os.Chmod(path+".new", 0o644), patiently(func() error { return os.Rename(path+".new", path) }))
}
