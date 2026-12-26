package engine

import (
	"sync/atomic"
	"time"
)

// teller keeps refused packets from filling the memory and the log. It counts
// for each sender and lets one line through from time to time. Its work and its
// size must never depend on what a sender puts into its packets.
type teller struct {
	last [256]atomic.Int64
	n    [256]atomic.Uint64
}

const tellEvery = 10 * time.Second

// tell counts one refused packet. When it is time for a line in the log it
// returns how many there were since the last one.
func (t *teller) tell(from byte) (n uint64, now bool) {
	t.n[from].Add(1)
	at, old := time.Now().UnixNano(), t.last[from].Load()
	if at-old < int64(tellEvery) || !t.last[from].CompareAndSwap(old, at) {
		return 0, false
	}
	return t.n[from].Swap(0), true
}
