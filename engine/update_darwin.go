package engine

import (
	"os"
	"syscall"
)

// launchd ends everything in the group of a service together with it.
var ofItsOwn = &syscall.SysProcAttr{Setsid: true}

func canUpdate() bool { return os.Geteuid() == 0 && os.Getppid() == 1 }
