package engine

import (
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

var ofItsOwn = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}

func canUpdate() bool {
	yes, err := svc.IsWindowsService()
	return err == nil && yes
}
