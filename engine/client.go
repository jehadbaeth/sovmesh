package engine

import (
	"encoding/json"
	"errors"
	"os"
)

// Client is one device inside an app, such as on a phone. There the app starts
// and stops it, not a service.
type Client struct{ d *daemon }

func NewClient(dir string, sys System) *Client {
	return &Client{&daemon{dir: dir, sys: sys, quit: func() {}}}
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
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	if c.d.node != nil {
		return nil
	}
	return c.d.startNode(st)
}

func (c *Client) Stop() {
	c.d.mu.Lock()
	n := c.d.node
	c.d.node = nil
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

// Manage adds, removes or renames a device, if the hub allows it to this one.
// The answer to "add" is the code for the new device.
func (c *Client) Manage(op, text, pin string) (string, error) { return c.d.manage(op, text, pin) }
