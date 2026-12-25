package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func home() string {
	p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		p = `C:\ProgramData`
	}
	return filepath.Join(p, "sovmesh")
}

// Where the installed service keeps its things.
func DefaultDir() string    { return filepath.Join(home(), "state") }
func DefaultSocket() string { return filepath.Join(home(), "run", "mesh.sock") }
func HostsFile() string {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		sys = `C:\Windows\System32`
	}
	return filepath.Join(sys, "drivers", "etc", "hosts")
}

// The rights come from the folder, see PreparePlace.
func openToAll(string) error { return nil }

const writesHosts = true

const (
	adminsOnly = "O:BAG:SYD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	// Users may look into the folder, and read and write to the socket in it, but
	// not replace the socket with their own.
	usersMayTalk = adminsOnly + "(A;;0x1200a9;;;BU)(A;OIIO;0x12019f;;;BU)"
)

// PreparePlace makes the folders of the service. Any user may create folders
// next to ours, so one that somebody else has put there is not used.
func PreparePlace() error {
	for _, d := range []struct{ path, rights string }{{home(), adminsOnly + "(A;;0x1200a9;;;BU)"}, {DefaultDir(), adminsOnly}, {filepath.Dir(DefaultSocket()), usersMayTalk}} {
		sd, err := windows.SecurityDescriptorFromString(d.rights)
		if err != nil {
			return err
		}
		p, err := windows.UTF16PtrFromString(d.path)
		if err != nil {
			return err
		}
		sa := &windows.SecurityAttributes{SecurityDescriptor: sd}
		sa.Length = 24
		err = windows.CreateDirectory(p, sa)
		if err == nil {
			continue
		}
		if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return fmt.Errorf("%s: %w", d.path, err)
		}
		if i, err := os.Lstat(d.path); err != nil || i.Mode()&os.ModeType != os.ModeDir {
			return fmt.Errorf("%s is not a normal folder, please delete it", d.path)
		}
		old, err := windows.GetNamedSecurityInfo(d.path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		if o, _, err := old.Owner(); err != nil || !o.IsWellKnown(windows.WinBuiltinAdministratorsSid) && !o.IsWellKnown(windows.WinLocalSystemSid) {
			return fmt.Errorf("%s belongs to another user, please delete it", d.path)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			return err
		}
		if err := windows.SetNamedSecurityInfo(d.path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
			return fmt.Errorf("%s: %w", d.path, err)
		}
	}
	return nil
}

// RemovePlace deletes everything, also the keys.
func RemovePlace() error { return os.RemoveAll(home()) }

// LogFile is the diary of the service. It starts anew when it has become long.
func LogFile() (*os.File, error) {
	p := filepath.Join(home(), "state", "mesh.log")
	if i, err := os.Stat(p); err == nil && i.Size() > 1<<20 {
		_ = os.Rename(p, p+".old")
	}
	return os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}
