//go:build !linux

package engine

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// UpdateDir is in the folder of the keys, which only the system can open.
var (
	UpdateDir       = filepath.Join(DefaultDir(), "update")
	updateStateFile = filepath.Join(UpdateDir, "state.json")
)

// startUpdate starts a copy of this program. The copy has another name and does
// not belong to the service, because the update stops and replaces both.
func startUpdate(show bool) error {
	if err := os.MkdirAll(UpdateDir, 0o700); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	helper := filepath.Join(UpdateDir, "sovmesh-update"+filepath.Ext(self))
	_ = os.Remove(helper)
	out, err := os.OpenFile(helper, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	s := readUpdateState(updateStateFile)
	s.Step, s.Done, s.Why, s.Time = "starting", 0, "", time.Now().Unix()
	if err := writeOpen(updateStateFile, s); err != nil { // so that nobody starts a second one
		return err
	}
	args := []string{"apply-update"}
	if show {
		args = append(args, "-show")
	}
	c := exec.Command(helper, args...)
	c.Dir, c.SysProcAttr = UpdateDir, ofItsOwn
	if err := c.Start(); err != nil {
		s.Step, s.Why = "", err.Error()
		_ = writeOpen(updateStateFile, s)
		return err
	}
	return c.Process.Release()
}
