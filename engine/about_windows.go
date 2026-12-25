package engine

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func windowsName() string {
	v := windows.RtlGetVersion()
	switch {
	case v.ProductType != 1:
		return "Windows Server"
	case v.BuildNumber >= 22000:
		return "Windows 11"
	}
	return fmt.Sprintf("Windows %d", v.MajorVersion)
}
