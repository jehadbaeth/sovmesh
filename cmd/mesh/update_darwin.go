package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
)

const appPlace = "/Applications/sovmesh.app"

// applyUpdate is a copy of the service that the service has started. An open app
// sees that it has been replaced, and starts again by itself.
func applyUpdate(socket string, _ bool) error {
	if os.Geteuid() != 0 {
		return errors.New("this is for the system. Please use: mesh update")
	}
	logToUpdateFile()
	kind := "intel"
	if runtime.GOARCH == "arm64" {
		kind = "apple-silicon"
	}
	return engine.Installer{
		Dir:     filepath.Join(engine.UpdateDir, "files"),
		State:   filepath.Join(engine.UpdateDir, "state.json"),
		File:    func(v string) string { return "sovmesh-" + v + "-macos-" + kind + ".dmg" },
		Install: installUpdate,
		Status:  func() (*engine.Status, error) { return statusOf(socket) },
		Patient: 2 * time.Minute,
		Log:     log.Printf,
	}.Run(context.Background())
}

func installUpdate(image string) error {
	run := func(args ...string) error {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	at := filepath.Join(filepath.Dir(image), "image")
	if err := os.MkdirAll(at, 0o700); err != nil {
		return err
	}
	if err := run("/usr/bin/hdiutil", "attach", "-quiet", "-nobrowse", "-readonly", "-mountpoint", at, image); err != nil {
		return err
	}
	defer func() { _ = run("/usr/bin/hdiutil", "detach", "-quiet", "-force", at) }()
	inside := ""
	_ = filepath.WalkDir(filepath.Join(at, "sovmesh.app"), func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.Type().IsRegular() && e.Name() == "mesh" {
			inside = p
		}
		return nil
	})
	if inside == "" {
		return errors.New("the disk image has no program")
	}
	// The app only where it was. Somebody may use nothing but the command.
	if i, err := os.Lstat(appPlace); err == nil && i.IsDir() {
		// Not next to the old one: people may write there, and could exchange what
		// we copy with all rights. This folder is on the same volume.
		fresh, old := filepath.Join(filepath.Dir(image), "new.app"), filepath.Join(filepath.Dir(image), "old.app")
		if err := errors.Join(os.RemoveAll(fresh), os.RemoveAll(old)); err != nil {
			return err
		}
		if err := run("/bin/cp", "-R", filepath.Join(at, "sovmesh.app"), fresh); err != nil {
			return err
		}
		if o, ok := i.Sys().(*syscall.Stat_t); ok { // or its owner could not put it into the bin any more
			if err := run("/usr/sbin/chown", "-R", "-h", fmt.Sprintf("%d:%d", o.Uid, o.Gid), fresh); err != nil {
				return err
			}
		}
		if err := os.Rename(appPlace, old); err != nil {
			return err
		}
		if err := os.Rename(fresh, appPlace); err != nil {
			return errors.Join(err, os.Rename(old, appPlace))
		}
		_ = os.RemoveAll(old)
	}
	return run(inside, "install")
}
