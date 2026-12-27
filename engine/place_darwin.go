package engine

import "os"

const place = "/Library/Application Support/sovmesh"

// Where the installed service keeps its things.
func DefaultDir() string    { return place + "/state" }
func DefaultSocket() string { return "/var/run/sovmesh/mesh.sock" }
func HostsFile() string     { return "/etc/hosts" }

// openToAll lets every user talk to the service, which checks the caller.
func openToAll(socket string) error { return os.Chmod(socket, 0o666) }

const writesHosts = true

// RemovePlace deletes everything, also the keys.
func RemovePlace() error { return os.RemoveAll(place) }
