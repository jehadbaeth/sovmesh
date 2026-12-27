//go:build !linux

package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/jehadbaeth/sovmesh/engine"
)

// logToUpdateFile: there is no terminal, and the logbook belongs to the service
// that is about to be replaced.
func logToUpdateFile() {
	if f, err := os.OpenFile(filepath.Join(engine.UpdateDir, "update.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		log.SetOutput(f)
	}
}
