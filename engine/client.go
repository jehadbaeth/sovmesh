package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
)

// Client is one device inside an app, such as on a phone. There the app starts
// and stops it, not a service.
type Client struct {
	d        *daemon
	once     sync.Once
	commands http.Handler
}

func NewClient(dir string, sys System) *Client {
	d := &daemon{dir: dir, sys: sys, quit: func() {}}
	if err := d.loadSettings(); err != nil {
		log.Print("settings: ", err)
	}
	return &Client{d: d}
}

func (c *Client) state() (st nodeState, err error) {
	b, err := os.ReadFile(c.d.file("node.json"))
	if err != nil {
		return st, errors.New("this device has not joined a mesh yet")
	}
	return st, json.Unmarshal(b, &st)
}

// Address is the mesh address, or empty before joining.
func (c *Client) Address() string {
	st, err := c.state()
	if err != nil {
		return ""
	}
	return MeshIP(st.ID).String()
}

// Join uses a one-time code. Start connects afterwards.
func (c *Client) Join(code string) error {
	if c.Address() != "" {
		return errors.New("this device already belongs to a mesh")
	}
	done, err := c.d.claim()
	if err != nil {
		return err
	}
	defer done()
	_, err = c.d.pair(code)
	return err
}

func (c *Client) Start() error {
	st, err := c.state()
	if err != nil {
		return err
	}
	return c.d.startNode(st)
}

func (c *Client) Stop() {
	c.d.mu.Lock()
	n := c.d.node
	c.d.node = nil
	if n != nil {
		n.mu.Lock()
		if n.reopening {
			r := n.routes
			c.d.routes = &r
		}
		n.mu.Unlock()
	}
	c.d.mu.Unlock()
	if n != nil {
		n.stop()
	}
}

// Leave deletes the key and all settings of this device.
func (c *Client) Leave() error {
	c.Stop()
	return c.d.leave()
}

// Ping measures the way to a device, given by name or mesh address.
func (c *Client) Ping(to string) (Pong, error) { return c.d.ping(to) }

func (c *Client) Status() Status { return c.d.status() }

// NetworkChanged has to be called when the system has a new way out, such as
// Wi-Fi instead of mobile data.
func (c *Client) NetworkChanged() {
	c.d.mu.Lock()
	n := c.d.node
	c.d.mu.Unlock()
	if n != nil {
		n.moved()
	}
}

// answer keeps what a command answers.
type answer struct {
	bytes.Buffer
	head http.Header
	code int
}

func (a *answer) Header() http.Header { return a.head }
func (a *answer) WriteHeader(code int) {
	if a.code == 0 {
		a.code = code
	}
}

// Ask is one command, the same as over the socket of the service, see commands.
func (c *Client) Ask(method, path, body, pin string) (string, error) {
	c.once.Do(func() { c.commands = c.d.commands() })
	r, err := http.NewRequest(method, "http://mesh"+path, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	if pin != "" {
		r.Header.Set(pinHeader, pin)
	}
	a := &answer{head: http.Header{}}
	// The app and its person own this device.
	c.commands.ServeHTTP(a, r.WithContext(context.WithValue(r.Context(), callerKey{}, caller{root: true})))
	if a.code != 0 && a.code != http.StatusOK {
		return "", errors.New(strings.TrimSpace(a.String()))
	}
	return a.String(), nil
}

// SendFile sends an open file and closes it. It goes on after interruptions.
func (c *Client) SendFile(ctx context.Context, q Sending, f *os.File) error {
	defer f.Close()
	return c.SendAll(ctx, q, func(offset int64) (io.ReadCloser, error) {
		// Not Seek: an attempt that has just failed may still be reading.
		return io.NopCloser(io.NewSectionReader(f, offset, q.Size-offset)), nil
	})
}

// FilePath is where a received file lies until the app has taken it.
func (c *Client) FilePath(id string) (string, error) {
	f, _, err := c.d.files().take(id)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return f.Name(), nil
}

// WatchUpdates looks for new versions while the app runs. It does not come back.
func (c *Client) WatchUpdates() {
	c.d.update.now = make(chan struct{}, 1)
	c.d.updateLoop()
}

// FetchUpdate gets the file of the newest version for this app and checks it. The
// installer of the system does the rest.
func (c *Client) FetchUpdate(file func(version string) string) (path string, err error) {
	d := c.d
	tell := func(s UpdateState) { d.mu.Lock(); d.update.state = s; d.mu.Unlock() }
	d.mu.Lock()
	busy := d.update.state.Step != ""
	if !busy {
		d.update.state = UpdateState{Step: "downloading"}
	}
	d.mu.Unlock()
	if busy {
		return "", errors.New("an update is already running")
	}
	defer func() {
		s := UpdateState{}
		if err != nil {
			s.Why = err.Error()
		}
		tell(s)
	}()
	r, err := fetchRelease(context.Background(), http.DefaultClient, "")
	if err != nil {
		return "", err
	}
	if !newer(r.Version, Version) {
		return "", errors.New("this is already the newest version")
	}
	path = d.file("update.new")
	return path, r.fetchFile(context.Background(), http.DefaultClient, file(r.Version), path, func(done, all int64) {
		tell(UpdateState{Step: "downloading", Done: int(done * 100 / max(1, all))})
	})
}
