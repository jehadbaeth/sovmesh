package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
)

const (
	program  = "/usr/local/bin/mesh"
	unitFile = "/etc/systemd/system/mesh.service"
	unitMark = "# Written by mesh install."
)

// The service runs as a user that exists only while it runs, and with the one
// right to manage network interfaces.
const unit = unitMark + `
[Unit]
Description=Mesh between your own devices
Wants=network-online.target
After=network-online.target
StartLimitIntervalSec=0

[Service]
ExecStart=` + program + ` run
Restart=always
RestartSec=2
DynamicUser=yes
StateDirectory=mesh
StateDirectoryMode=0700
RuntimeDirectory=mesh
AmbientCapabilities=CAP_NET_ADMIN
CapabilityBoundingSet=CAP_NET_ADMIN
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
DevicePolicy=closed
DeviceAllow=/dev/net/tun rw
ProtectClock=yes
ProtectHostname=yes
ProtectKernelLogs=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectControlGroups=yes
ProtectProc=invisible
RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK AF_UNIX
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM
UMask=0077

[Install]
WantedBy=multi-user.target
`

// The names go through a second, short program run, because the service itself
// may not write to /etc. It runs only when they have changed.
const (
	namesUnit = "/etc/systemd/system/mesh-names.service"
	namesPath = "/etc/systemd/system/mesh-names.path"
)

const namesUnitText = unitMark + `
[Unit]
Description=Names of your own devices for /etc/hosts
StartLimitIntervalSec=0

[Service]
Type=oneshot
ExecStart=` + program + ` apply-names
CapabilityBoundingSet=
NoNewPrivileges=yes
ProtectSystem=strict
ReadWritePaths=/etc/hosts
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
PrivateNetwork=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=none
RestrictNamespaces=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
`

const namesPathText = unitMark + `
[Unit]
Description=Watches for new names of your own devices

[Path]
PathChanged=/run/mesh/hosts

[Install]
WantedBy=multi-user.target
`

// Updates need all rights, which the service does not have. It can only wake this
// one up, see engine/update.go.
const (
	updateUnit = "/etc/systemd/system/mesh-update.service"
	updatePath = "/etc/systemd/system/mesh-update.path"
)

const updateUnitText = unitMark + `
[Unit]
Description=Installs a new version of sovmesh
StartLimitIntervalSec=0

[Service]
Type=oneshot
ExecStart=` + program + ` apply-update
StateDirectory=mesh-update
StateDirectoryMode=0755
TimeoutStartSec=12h
PrivateTmp=yes
ProtectHome=yes
`

const updatePathText = unitMark + `
[Unit]
Description=Waits until sovmesh asks for its update

[Path]
PathChanged=/run/mesh/update

[Install]
WantedBy=multi-user.target
`

// The service starts only when there is a network already. If the internet of this
// computer goes through home, this closes it before that.
//
// It must not wait for anything that waits for the network. systemd breaks such
// a circle by leaving a unit out, and that has been the one for SSH.
const blockUnit = "/etc/systemd/system/mesh-block.service"

const blockUnitText = unitMark + `
[Unit]
Description=Keeps traffic from going past home while the computer starts
DefaultDependencies=no
RequiresMountsFor=/var/lib/private/mesh /usr/local/bin
After=nftables.service
Wants=network-pre.target
Before=network-pre.target shutdown.target
Conflicts=shutdown.target

[Service]
Type=oneshot
ExecStart=` + program + ` block
CapabilityBoundingSet=CAP_NET_ADMIN CAP_DAC_READ_SEARCH
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
RestrictAddressFamilies=AF_NETLINK
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
`

// namesNow: whoever installs again keeps the choice from before.
func namesNow() bool {
	_, there := os.Stat(unitFile)
	_, err := os.Stat(namesPath)
	return there != nil || err == nil
}

func mayChangeSystem() bool { return os.Geteuid() == 0 }

// service: systemd needs nothing special.
func service(run func() error) error { return run() }

func setup(install bool, incoming *bool, purge, show, names bool) error {
	if !show && os.Geteuid() != 0 {
		return errors.New("this needs root, please use sudo. To see what it does, add -show")
	}
	run := func(args ...string) error {
		fmt.Println("  " + strings.Join(args, " "))
		if show {
			return nil
		}
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	write := func(path, text string) error {
		fmt.Println("  write " + path)
		if show {
			return nil
		}
		return os.WriteFile(path, []byte(text), 0o644)
	}
	removeNames := func() error {
		if _, err := os.Stat(namesPath); err != nil {
			return nil
		}
		if err := run("systemctl", "disable", "--now", "mesh-names.path"); err != nil {
			return err
		}
		fmt.Println("  remove the names from /etc/hosts")
		if !show {
			if err := engine.ApplyHosts("", "/etc/hosts"); err != nil {
				return err
			}
		}
		return run("rm", "-f", namesPath, namesUnit)
	}
	firewall := exec.Command("firewall-cmd", "--state").Run() == nil
	old, err := os.ReadFile(unitFile)
	ours := err == nil && strings.HasPrefix(string(old), unitMark)
	if err == nil && !ours {
		return errors.New(unitFile + " exists and is not from this program")
	}
	if !install {
		if !ours {
			return errors.New("the service is not installed")
		}
		if err := run("systemctl", "disable", "--now", "mesh.service"); err != nil {
			return err
		}
		if err := removeNames(); err != nil {
			return err
		}
		if _, err := os.Stat(updatePath); err == nil {
			if err := errors.Join(run("systemctl", "disable", "--now", "mesh-update.path"), run("rm", "-f", updatePath, updateUnit), run("rm", "-rf", engine.UpdateDir)); err != nil {
				return err
			}
		}
		if _, err := os.Stat(blockUnit); err == nil {
			if err := errors.Join(run("systemctl", "disable", "mesh-block.service"), run("rm", "-f", blockUnit)); err != nil {
				return err
			}
		}
		if !show {
			engine.ReleaseMesh() // or there could be no internet after a crash
		}
		if firewall {
			for _, a := range [][]string{{}, {"--permanent"}} {
				q := append(append([]string{}, a...), "--zone=trusted", "--query-interface=mesh0")
				if exec.Command("firewall-cmd", q...).Run() == nil {
					if err := run(append(append([]string{"firewall-cmd"}, a...), "--zone=trusted", "--remove-interface=mesh0")...); err != nil {
						return err
					}
				}
			}
		}
		if err := run("rm", "-f", unitFile, program); err != nil {
			return err
		}
		if purge {
			if err := run("rm", "-rf", "/var/lib/private/mesh", "/var/lib/mesh"); err != nil {
				return err
			}
		}
		return run("systemctl", "daemon-reload")
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	if _, err := os.Lstat(program); err == nil && !ours {
		return errors.New(program + " exists and is not from this program")
	}
	if self != program {
		// a new file, so a running service keeps its old one until the restart
		if err := run("install", "-m", "755", self, program+".new"); err != nil {
			return err
		}
		if err := run("mv", "-f", program+".new", program); err != nil {
			return err
		}
	}
	if err := errors.Join(write(unitFile, unit), write(blockUnit, blockUnitText), write(updateUnit, updateUnitText), write(updatePath, updatePathText)); err != nil {
		return err
	}
	steps := [][]string{{"systemctl", "enable", "mesh-block.service"}, {"systemctl", "enable", "--now", "mesh-update.path"}}
	if names {
		if err := errors.Join(write(namesUnit, namesUnitText), write(namesPath, namesPathText)); err != nil {
			return err
		}
		// Before the service, which writes the names as it starts.
		steps = append(steps, []string{"systemctl", "enable", "--now", "mesh-names.path"})
	} else if err := removeNames(); err != nil {
		return err
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	steps = append(steps, []string{"systemctl", "enable", "mesh.service"}, []string{"systemctl", "restart", "mesh.service"})
	// The running service, if it knows this, keeps the block until the new one is
	// there. Older ones simply end from it, and start again below.
	if !show {
		_ = exec.Command("systemctl", "kill", "--kill-whom=main", "-s", "HUP", "mesh.service").Run()
	}
	for _, a := range steps {
		if err := run(a...); err != nil {
			return err
		}
	}
	// The next command is often "mesh join". The service needs a moment.
	for i := 0; !show && i < 50; i++ {
		if c, err := net.Dial("unix", engine.DefaultSocket()); err == nil {
			c.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if incoming != nil && firewall {
		change := "--change-interface=mesh0"
		if !*incoming {
			change = "--remove-interface=mesh0"
		}
		for _, a := range [][]string{{"--permanent"}, {}} {
			if err := run(append(append([]string{"firewall-cmd"}, a...), "--zone=trusted", change)...); err != nil {
				return err
			}
		}
	} else if firewall {
		fmt.Println("firewalld is active. If your other devices should reach services on this computer, run this again with -allow-incoming.")
	}
	return nil
}
