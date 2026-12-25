package engine

import "testing"

func TestOnlyRootMayChange(t *testing.T) {
	if !allowed(0, 500) || !allowed(500, 500) || allowed(1000, 500) || allowed(65534, 500) {
		t.Fatal("wrong callers allowed")
	}
}
