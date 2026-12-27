package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/jehadbaeth/sovmesh/engine"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// applyUpdate is a copy of the service that the service has started, with another
// name, because the setup program ends every mesh.exe and sovmesh.exe.
func applyUpdate(socket string, show bool) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("this is for the system. Please use: mesh update")
	}
	logToUpdateFile()
	open := appSessions()
	defer func() {
		for _, s := range open {
			if err := openApp(s, show); err != nil {
				log.Printf("the window of session %d does not come back: %v", s, err)
			}
		}
	}()
	return engine.Installer{
		Dir:     filepath.Join(engine.UpdateDir, "files"),
		State:   filepath.Join(engine.UpdateDir, "state.json"),
		File:    func(v string) string { return "sovmesh-" + v + "-windows-setup.exe" },
		Install: installUpdate,
		Status:  func() (*engine.Status, error) { return statusOf(socket) },
		Patient: 3 * time.Minute, // the network card can take long
		Log:     log.Printf,
	}.Run(context.Background())
}

// installUpdate leaves the choices of the first installation as they were.
func installUpdate(file string) error {
	c := exec.Command(file, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/UPDATE=1", "/LOG="+filepath.Join(engine.UpdateDir, "setup.log"))
	if err := c.Run(); err != nil {
		startService() // it may have given up after it had stopped the service
		if x := (*exec.ExitError)(nil); errors.As(err, &x) && x.ExitCode() == 7 { // see PrepareToInstall in sovmesh.iss
			return engine.ErrBusy
		}
		return fmt.Errorf("the setup program: %w", err)
	}
	return nil
}

func startService() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil {
		defer s.Close()
		if err := s.Start(); err != nil {
			log.Print("starting the service: ", err)
		}
	}
}

func appFile() (string, error) {
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	return filepath.Join(programs, "sovmesh", "sovmesh.exe"), err
}

// appSessions lists the people who have the window or its icon open now.
func appSessions() (all []uint32) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	seen := map[uint32]bool{}
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		var s uint32
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "sovmesh.exe") && windows.ProcessIdToSessionId(e.ProcessID, &s) == nil && s != 0 && !seen[s] {
			seen[s] = true
			all = append(all, s)
		}
	}
	return
}

// openApp starts the app as the person of that session, with their rights only.
func openApp(session uint32, show bool) error {
	for _, s := range appSessions() {
		if s == session { // nothing has closed it
			return nil
		}
	}
	file, err := appFile()
	if err != nil {
		return err
	}
	if _, err := os.Stat(file); err != nil {
		return err
	}
	var t windows.Token
	if err := windows.WTSQueryUserToken(session, &t); err != nil {
		return err
	}
	defer t.Close()
	var env *uint16
	if err := windows.CreateEnvironmentBlock(&env, t, false); err != nil {
		return err
	}
	defer windows.DestroyEnvironmentBlock(env)
	args := []string{file}
	if !show {
		args = append(args, "--hidden")
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	app, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(file))
	if err != nil {
		return err
	}
	desk, err := windows.UTF16PtrFromString(`winsta0\default`)
	if err != nil {
		return err
	}
	si := windows.StartupInfo{Desktop: desk}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcessAsUser(t, app, line, nil, nil, false, windows.CREATE_UNICODE_ENVIRONMENT, env, dir, &si, &pi); err != nil {
		return err
	}
	_ = windows.CloseHandle(pi.Thread)
	return windows.CloseHandle(pi.Process)
}
