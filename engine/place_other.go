//go:build !windows && !darwin

package engine

import "os"

// Where the installed service keeps its things.
func DefaultDir() string    { return "/var/lib/mesh" }
func DefaultSocket() string { return "/run/mesh/mesh.sock" }
func HostsFile() string     { return "/etc/hosts" }

// openToAll lets every user talk to the service, which checks the caller.
func openToAll(socket string) error { return os.Chmod(socket, 0o666) }

// The service may not write to /etc, a small helper does it.
const writesHosts = false
