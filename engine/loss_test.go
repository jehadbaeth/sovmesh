package engine

import (
	"strings"
	"testing"
	"time"
)

// The hub must forward without loss, not only fast enough for TCP to cope.
func TestHubForwardsWithoutLoss(t *testing.T) {
	a, b := startMesh(t)
	waitFor(t, "both online", 10*time.Second, func() bool { _, err := a.get(b, "/hello"); return err == nil })
	for range 2 {
		r := a.loss(3, 200, 100, 2*time.Millisecond)
		t.Logf("direct %v: %s", a.isDirect(b), r)
		if !strings.HasPrefix(r, "200 of 200") {
			t.Error("lost packets")
		}
	}
}
