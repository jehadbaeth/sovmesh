package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
)

const (
	updateAsked = "/run/mesh/update"
	appProgram  = "/opt/sovmesh/lib/app/resources/mesh"
)

// applyUpdate runs as root in mesh-update.service.
func applyUpdate(socket string, _ bool) error {
	if os.Geteuid() != 0 {
		return errors.New("this is for the system. Please use: mesh update")
	}
	// systemd also calls when the file goes away, as with each stop of the
	// service. Without this a version that fails would be tried for ever.
	if err := os.Remove(updateAsked); err != nil {
		return nil
	}
	kind := packageKind()
	return engine.Installer{
		Dir:   filepath.Join(engine.UpdateDir, "files"),
		State: filepath.Join(engine.UpdateDir, "state.json"),
		File: func(v string) string {
			switch kind {
			case "deb":
				return "sovmesh_" + v + "_amd64.deb"
			case "rpm":
				return "sovmesh-" + v + "-1.x86_64.rpm"
			case "pacman":
				return "sovmesh-" + v + "-1-x86_64.pkg.tar.zst"
			}
			return "sovmesh-" + v + "-linux-" + runtime.GOARCH + ".tar.gz"
		},
		Install: func(file string) error { return installUpdate(kind, file) },
		Status:  func() (*engine.Status, error) { return statusOf(socket) },
		Patient: 2 * time.Minute,
		Log:     log.Printf,
	}.Run(context.Background())
}

// packageKind says which package manager has installed the app, if one has. Then
// the app and the service have to stay together.
func packageKind() string {
	for kind, ask := range map[string][]string{
		"deb":    {"dpkg-query", "-S", appProgram},
		"rpm":    {"rpm", "-qf", appProgram},
		"pacman": {"pacman", "-Qqo", appProgram},
	} {
		if exec.Command(ask[0], ask[1:]...).Run() == nil {
			return kind
		}
	}
	return ""
}

func installUpdate(kind, file string) error {
	run := func(args ...string) error {
		c := exec.Command(args[0], args[1:]...)
		c.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "LC_ALL=C")
		out, err := c.CombinedOutput()
		if err != nil {
			text := strings.TrimSpace(string(out))
			return fmt.Errorf("%s: %w: %s", args[0], err, text[max(0, len(text)-300):])
		}
		return nil
	}
	switch kind {
	case "deb":
		return run("dpkg", "--force-confold", "-i", file)
	case "rpm":
		return run("rpm", "-U", "--oldpackage", "--replacepkgs", file)
	case "pacman":
		return run("pacman", "-U", "--noconfirm", file)
	}
	to := filepath.Join(filepath.Dir(file), "mesh")
	if err := unpackProgram(file, to); err != nil {
		return err
	}
	defer os.Remove(to)
	names := "-names=true"
	if _, err := os.Stat(namesPath); err != nil {
		names = "-names=false"
	}
	return run(to, "install", names)
}

// unpackProgram takes only the one program out of the archive.
func unpackProgram(file, to string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err == io.EOF {
			return errors.New("the archive has no program")
		}
		if err != nil {
			return err
		}
		if path.Base(h.Name) != "mesh" || h.Typeflag != tar.TypeReg {
			continue
		}
		_ = os.Remove(to)
		out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, io.LimitReader(t, 200<<20))
		return errors.Join(err, out.Sync(), out.Close())
	}
}
