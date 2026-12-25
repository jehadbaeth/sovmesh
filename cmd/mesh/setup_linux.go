package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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

func setup(install, incoming, purge, show bool) error {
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
	fmt.Println("  write " + unitFile)
	if !show {
		if err := os.WriteFile(unitFile, []byte(unit), 0o644); err != nil {
			return err
		}
	}
	for _, a := range [][]string{{"daemon-reload"}, {"enable", "mesh.service"}, {"restart", "mesh.service"}} {
		if err := run(append([]string{"systemctl"}, a...)...); err != nil {
			return err
		}
	}
	if incoming && firewall {
		for _, a := range [][]string{{"--permanent"}, {}} {
			if err := run(append(append([]string{"firewall-cmd"}, a...), "--zone=trusted", "--change-interface=mesh0")...); err != nil {
				return err
			}
		}
	} else if firewall {
		fmt.Println("firewalld is active. If your other devices should reach services on this computer, run this again with -allow-incoming.")
	}
	return nil
}
