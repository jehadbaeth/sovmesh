package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	serviceName  = "sovmesh"
	ruleTunnel   = "sovmesh"
	ruleIncoming = "sovmesh, services for my devices"
)

// keepBlock is sent by the installer before it stops the service: a newer version
// is about to take over, so everything stays closed until then. An older one
// would not know the block, so a normal stop removes it.
const keepBlock = svc.Cmd(128)

// namesNow: whoever installs again keeps the choice from before.
func namesNow() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\`+serviceName, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	s, _, err := k.GetStringValue("ImagePath")
	return err != nil || !strings.Contains(s, "-names=false")
}

func mayChangeSystem() bool { return windows.GetCurrentProcessToken().IsElevated() }

type handler struct{ run func() error }

func (h handler) Execute(_ []string, ask <-chan svc.ChangeRequest, tell chan<- svc.Status) (bool, uint32) {
	tell <- svc.Status{State: svc.StartPending}
	over := make(chan error, 1)
	go func() { over <- h.run() }()
	now := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	tell <- now
	var asked time.Time
	for {
		select {
		case err := <-over:
			log.Print("stopped: ", err)
			return true, 1 // Windows starts it again
		case q := <-ask:
			switch q.Cmd {
			case svc.Interrogate:
				tell <- now
			case keepBlock:
				asked = time.Now()
			case svc.Stop, svc.Shutdown:
				keep := q.Cmd == svc.Shutdown || time.Since(asked) < time.Minute
				log.Printf("stopped by Windows, keep the block: %v", keep)
				tell <- svc.Status{State: svc.StopPending}
				if !keep {
					engine.ReleaseMesh()
				}
				return false, 0
			}
		}
	}
}

// service runs in the foreground, or under the service manager of Windows.
func service(run func() error) error {
	if yes, err := svc.IsWindowsService(); err != nil || !yes {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		go func() {
			<-stop
			engine.ReleaseMesh()
			os.Exit(0)
		}()
		return errors.Join(err, run())
	}
	if err := engine.PreparePlace(); err != nil {
		return err
	}
	return svc.Run(serviceName, handler{run})
}

func setup(install bool, incoming *bool, purge, show, names bool) error {
	if !show && !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("this needs administrator rights. Please open the terminal with “Run as administrator”")
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// do says what happens, and does it unless only the list is wanted.
	do := func(what string, f func() error) error {
		fmt.Println("  " + what)
		if show {
			return nil
		}
		if err := f(); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		return nil
	}
	firewall := func(args ...string) error {
		out, err := exec.Command(filepath.Join(sys, "netsh.exe"), append([]string{"advfirewall", "firewall"}, args...)...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if install {
		// The service has all rights, so nobody else may be able to replace it.
		programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(strings.ToLower(self), strings.ToLower(programs)+`\`) {
			return fmt.Errorf("the program has to be in %s. Please use the setup program", programs)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(self), "wintun.dll")); err != nil {
			return errors.New("wintun.dll has to be next to this program")
		}
	}
	var m *mgr.Mgr
	var s *mgr.Service
	if !show {
		if m, err = mgr.Connect(); err != nil {
			return err
		}
		defer m.Disconnect()
		if s, err = m.OpenService(serviceName); err != nil {
			s = nil
		} else {
			defer func() { s.Close() }()
			if err := do("stop the service", func() error { return stopService(s, install) }); err != nil {
				return err
			}
		}
	}
	if !install {
		if s == nil && !show {
			return errors.New("the service is not installed")
		}
		err := errors.Join(
			do("remove the service", func() error { return s.Delete() }),
			do("remove the block of the internet through home", func() error { engine.ReleaseMesh(); return nil }),
			do("remove the names from "+engine.HostsFile(), func() error { return engine.ApplyHosts("", engine.HostsFile()) }),
			do("remove the firewall rules", func() error {
				for _, r := range []string{ruleTunnel, ruleIncoming} {
					_ = firewall("delete", "rule", "name="+r) // an error means that there is none
				}
				return nil
			}))
		if purge {
			err = errors.Join(err, do("delete the keys and settings", engine.RemovePlace))
		}
		return err
	}
	if err := do("make the folders for keys and settings", engine.PreparePlace); err != nil {
		return err
	}
	args := []string{"run", fmt.Sprintf("-names=%v", names)}
	if err := do("set up the service "+serviceName, func() error {
		c := mgr.Config{StartType: mgr.StartAutomatic, DisplayName: "sovmesh", Description: "Connects this computer with your own devices", Dependencies: []string{"Tcpip"}}
		if s == nil {
			if s, err = m.CreateService(serviceName, self, c, args...); err != nil {
				s = nil
				return err
			}
		} else {
			old, err := s.Config()
			if err != nil {
				return err
			}
			c.ServiceType, c.ErrorControl = old.ServiceType, old.ErrorControl
			c.BinaryPathName = windows.ComposeCommandLine(append([]string{self}, args...))
			if err := s.UpdateConfig(c); err != nil {
				return err
			}
		}
		again := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 2 * time.Second}
		return errors.Join(s.SetRecoveryActions([]mgr.RecoveryAction{again, again, again}, 60), s.SetRecoveryActionsOnNonCrashFailures(true))
	}); err != nil {
		return err
	}
	if err := do("allow the encrypted packets in the firewall", func() error {
		_ = firewall("delete", "rule", "name="+ruleTunnel)
		return firewall("add", "rule", "name="+ruleTunnel, "dir=in", "action=allow", "protocol=udp", "program="+self, "profile=any")
	}); err != nil {
		return err
	}
	if incoming != nil && !*incoming {
		if err := do("close the firewall for your other devices", func() error {
			_ = firewall("delete", "rule", "name="+ruleIncoming) // an error means that it is closed
			return nil
		}); err != nil {
			return err
		}
	}
	if incoming != nil && *incoming {
		if err := do("let your other devices reach this computer in the firewall", func() error {
			_ = firewall("delete", "rule", "name="+ruleIncoming)
			return firewall("add", "rule", "name="+ruleIncoming, "dir=in", "action=allow", "localip=10.77.0.0/24", "remoteip=10.77.0.0/24", "profile=any")
		}); err != nil {
			return err
		}
	}
	return do("start the service", func() error { return s.Start() })
}

func stopService(s *mgr.Service, update bool) error {
	st, err := s.Query()
	if err != nil || st.State == svc.Stopped {
		return err
	}
	if update {
		_, _ = s.Control(keepBlock) // an older version does not know it
	}
	if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	for range 100 {
		if st, err = s.Query(); err != nil || st.State == svc.Stopped {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("it does not stop")
}
