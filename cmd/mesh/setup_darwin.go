package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
)

// The service runs as root, so nobody else may be able to replace it. With
// Homebrew /usr/local/bin belongs to a user, so that has only a link.
const (
	program  = "/Library/Application Support/sovmesh/bin/mesh"
	link     = "/usr/local/bin/mesh"
	label    = "io.github.jehadbaeth.sovmesh"
	unitFile = "/Library/LaunchDaemons/" + label + ".plist"
	alf      = "/usr/libexec/ApplicationFirewall/socketfilterfw"
)

func unit(names bool) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + label + `</string>
<key>ProgramArguments</key><array><string>` + program + `</string><string>run</string><string>-names=` + fmt.Sprint(names) + `</string></array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>2</integer>
<key>ProcessType</key><string>Interactive</string>
<key>Umask</key><integer>63</integer>
</dict></plist>
`
}

// namesNow: whoever installs again keeps the choice from before.
func namesNow() bool {
	b, _ := os.ReadFile(unitFile)
	return !strings.Contains(string(b), "-names=false")
}

func mayChangeSystem() bool { return os.Geteuid() == 0 }

// service makes the folders, because /var/run is empty after each start of the
// computer.
func service(run func() error) error {
	if os.Geteuid() == 0 {
		if err := errors.Join(engine.OwnGroup(), engine.PreparePlace()); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	return run()
}

func setup(install bool, _ *bool, purge, show, names bool) error {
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
	loaded := func() bool { return exec.Command("/bin/launchctl", "print", "system/"+label).Run() == nil }
	stop := func() error {
		if !loaded() {
			return nil
		}
		if err := run("/bin/launchctl", "bootout", "system/"+label); err != nil {
			return err
		}
		for i := 0; !show && loaded() && i < 100; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		return nil
	}
	_, err := os.Stat(unitFile)
	there := err == nil
	ourLink := func() bool { to, err := os.Readlink(link); return err == nil && to == program }
	if !install {
		if !there && !show {
			return errors.New("the service is not installed")
		}
		if err := stop(); err != nil {
			return err
		}
		if !show {
			engine.ReleaseMesh() // or there could be no internet after a crash
			if err := engine.ApplyHosts("", engine.HostsFile()); err != nil {
				return err
			}
		}
		_ = run(alf, "--remove", program)
		if ourLink() {
			if err := run("/bin/rm", "-f", link); err != nil {
				return err
			}
		}
		if err := run("/bin/rm", "-rf", unitFile, filepath.Dir(program)); err != nil {
			return err
		}
		if purge && !show {
			return engine.RemovePlace()
		}
		return nil
	}

	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	if !show {
		if err := engine.PreparePlace(); err != nil {
			return err
		}
	}
	if self != program {
		for _, a := range [][]string{
			{"/bin/mkdir", "-p", filepath.Dir(program)},
			// a new file, so a running service keeps its old one until the restart
			{"/usr/bin/install", "-o", "root", "-g", "wheel", "-m", "755", self, program + ".new"},
			// Or macOS refuses to start what has come from the web.
			{"/usr/bin/xattr", "-c", program + ".new"},
			{"/bin/mv", "-f", program + ".new", program},
		} {
			if err := run(a...); err != nil {
				return err
			}
		}
	}
	if _, err := os.Lstat(link); err != nil {
		if err := errors.Join(run("/bin/mkdir", "-p", filepath.Dir(link)), run("/bin/ln", "-s", program, link)); err != nil {
			fmt.Println("  the command mesh is not in the path:", err)
		}
	} else if !ourLink() {
		fmt.Println("  " + link + " is another program, it stays")
	}
	fmt.Println("  write " + unitFile)
	if !show {
		if err := os.WriteFile(unitFile, []byte(unit(names)), 0o644); err != nil {
			return err
		}
	}
	if loaded() && !show {
		// The running service keeps the block until the new one is there.
		_ = exec.Command("/bin/launchctl", "kill", "SIGHUP", "system/"+label).Run()
	}
	if err := stop(); err != nil {
		return err
	}
	// The firewall of macOS asks about new programs, but nobody sees the question
	// of a service.
	_ = run(alf, "--add", program)
	_ = run(alf, "--unblockapp", program)
	for try := 0; ; try++ { // macOS may still be busy with the old one
		if err = run("/bin/launchctl", "bootstrap", "system", unitFile); err == nil || try == 5 {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		return err
	}
	// The next command is often "mesh join". The service needs a moment.
	for i := 0; !show && i < 100; i++ {
		if c, err := net.Dial("unix", engine.DefaultSocket()); err == nil {
			c.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if show {
		return nil
	}
	return errors.New("the service does not answer. This may say why: sudo " + program + " run")
}
