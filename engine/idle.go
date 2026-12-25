package engine

import (
	"errors"
	"time"
)

// Each packet keeps the radio of a phone awake for about 10 s. So a phone that
// nobody uses must send very little:
//
//   - The hub holds the answer to our question until there is news.
//   - Direct paths rest. The hub orders no races for them, and both sides stop
//     their checks. The first packet of an app goes through the hub and wakes
//     the direct path.
//   - What remains is one small packet every 25 s, which keeps the way from the
//     hub to the phone open.
//
// While apps exchange data, or a person looks at the status, all is as usual.

const (
	busyFor  = 10 * time.Second
	pingIdle = 10 * time.Second // some home routers close a port after 15 s
	holdFor  = 100 * time.Second
	lookFor  = 5 * time.Second // the app asks more often while it is open
)

var errPoked = errors.New("there is news for the hub")

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (n *node) keepalive() int {
	if n.saver {
		return 25
	}
	return keepalive
}

// resting tells whether we need no direct path to a device at the moment.
// Callers hold n.mu.
func (n *node) resting(id byte) bool {
	return n.saver && time.Since(n.start) > n.restAfter && n.route.quiet(id) > n.restAfter
}

// idle tells whether the hub may take its time. Callers hold n.mu.
func (n *node) idle() bool {
	if !n.saver || time.Since(n.looked) < lookFor || n.route.quiet(HubID) < busyFor {
		return false
	}
	for id := range n.peers {
		if n.peers[id].active || n.route.quiet(id) < busyFor || !n.resting(id) {
			return false
		}
	}
	return true
}

// look is called when a person looks at the status, which then has to be fresh.
func (n *node) look() {
	n.mu.Lock()
	idle := n.idle()
	n.looked = time.Now()
	n.mu.Unlock()
	if idle {
		poke(n.news)
	}
}

// tellHub ends a question that the hub is still holding, because our side of
// the state has changed.
func (n *node) tellHub() {
	if n.saver {
		poke(n.news)
	}
}

// hubOK tells whether the hub has answered lately. Callers hold n.mu.
func (n *node) hubOK() bool { return time.Since(n.synced) < onlineFor+n.held }
