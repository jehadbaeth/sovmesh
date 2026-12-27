package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// UpdateDir belongs to root, see mesh-update.service in cmd/mesh/setup_linux.go.
const UpdateDir = "/var/lib/mesh-update"

var updateStateFile = updateFile()

func updateFile() string {
	if runtime.GOOS == "android" { // the app does it with the installer of Android
		return ""
	}
	return filepath.Join(UpdateDir, "state.json")
}

func canUpdate() bool {
	_, err := os.Stat("/etc/systemd/system/mesh-update.path")
	return err == nil
}

// startUpdate wakes mesh-update.service. What is in the file does not matter.
func startUpdate(bool) error {
	return os.WriteFile("/run/mesh/update", []byte(time.Now().String()+"\n"), 0o600)
}
