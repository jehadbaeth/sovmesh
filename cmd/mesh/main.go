package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"time"

	"runtime"

	"github.com/jehadbaeth/sovmesh/engine"
	"rsc.io/qr"

	"golang.org/x/term"
)

const usage = `mesh connects your own devices, without anybody else's server.

  mesh status               show this computer and the other devices, -crypto for the encryption
  mesh ping NAME            measure the way to a device, live
  mesh send NAME FILE...    send files to another device
  mesh files, mesh get      what has arrived, and take it out into this folder
  mesh use internet on      send all internet traffic through home, or off again.
                            pause instead of on: 5 minutes for a login page
  mesh use home on          reach the printer and the router at home from elsewhere.
                            always instead of on: through the hub even at home
  mesh wake NAME            start a sleeping computer at home
  mesh check                what is good and bad about this network, and what to do
  mesh report               a text for somebody who helps you, without names and addresses
  mesh update               install the newest version, and go back if it does not work here
  mesh update check|off|tell|install  only look, or what happens by itself with new versions
  mesh services on|off      tell your other devices which web pages are on this computer
  mesh on, mesh off         switch the connection of this device
  mesh log                  what the service has done, -f goes on, -all gives everything
  sudo mesh allow USER      let a user manage the mesh without sudo, as the app needs it
  sudo mesh install         set up the background service on this computer
  sudo mesh uninstall       remove it again

On the computer that is always on:
  sudo mesh init            make it the hub, the meeting point of all devices
  sudo mesh add NAME        get a one-time code for a new device
  sudo mesh remove NAME     shut a device out
  sudo mesh rename OLD NEW  give a device another name, OLD is "hub" for the hub itself
  sudo mesh access NAME ... what a device may reach: all, none, or such as media:8096 internet
  sudo mesh admin NAME      let that device do all this too, with the PIN, -remove takes it back
  sudo mesh stun SERVER     public server to ask for the home's IPv4 address, or none
  sudo mesh share internet|home on|off
                            allow the devices to use the internet or the network at home
  sudo mesh pin             set the PIN that these devices need for it

On every other device:
  sudo mesh join            join, it asks for the code
  sudo mesh leave           leave the mesh and delete its key here

For special cases, in the foreground: mesh run, mesh hub, mesh node, mesh genkey.
Every command explains its options with -h.
`

// forSystem leaves out what this system does not have.
func forSystem(text string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(text, "sudo ", "")
	}
	return text
}

func ask(socket, method, path, body string) (string, error) {
	return askPin(socket, method, path, body, "")
}

func askPin(socket, method, path, body, pin string) (string, error) {
	c := http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}}
	r, err := http.NewRequest(method, "http://mesh"+path, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	r.Header.Set(engine.TicketHeader, engine.Ticket(socket))
	if pin != "" {
		r.Header.Set("Mesh-Pin", pin)
	}
	res, err := c.Do(r)
	if err != nil {
		return "", fmt.Errorf("the mesh service does not answer, is it installed? (%w)", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", errors.New(strings.TrimSpace(string(b)))
	}
	return string(b), nil
}

// change adds, removes or renames a device. Away from the hub this needs its PIN.
func change(socket, path, body string) (string, error) {
	out, err := changes(socket, [2]string{path, body})
	return strings.Join(out, ""), err
}

// rules is the request for "access".
func rules(name string, words []string, days float64) string {
	r := name + " " + strings.Join(words, " ")
	if days > 0 {
		r += " ends=" + strconv.FormatInt(time.Now().Add(time.Duration(days*24*float64(time.Hour))).Unix(), 10)
	}
	return r
}

// changes does several things with one PIN. A rule that says all is left out,
// because an older hub does not know rules.
func changes(socket string, all ...[2]string) (outs []string, err error) {
	out, err := ask(socket, "GET", "/status", "")
	if err != nil {
		return nil, err
	}
	var s engine.Status
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return nil, err
	}
	pin := ""
	if s.Role == "device" && s.MayChange && s.Admin {
		if pin, err = readPin("PIN of the mesh: "); err != nil {
			return nil, err
		}
	}
	for i, c := range all {
		if i > 0 && c[0] == "/access" && c[1] == all[0][1]+" all" {
			continue
		}
		out, err := askPin(socket, "POST", c[0], c[1], pin)
		if err != nil {
			if i > 0 && all[0][0] == "/add" { // a guest without its limits must not get in
				_, _ = askPin(socket, "POST", "/remove", all[0][1], pin)
			}
			return nil, err
		}
		outs = append(outs, out)
	}
	return outs, nil
}

// readPin asks without showing the digits, or takes one line from a pipe. There
// is no option for it, because others can see the options of a command.
func readPin(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		var p string
		_, err := fmt.Scanln(&p)
		return p, err
	}
	fmt.Fprint(os.Stderr, prompt)
	b, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return strings.TrimSpace(string(b)), err
}

func command(name string, args []string) {
	f := flag.NewFlagSet("mesh "+name, flag.ExitOnError)
	socket := f.String("socket", engine.DefaultSocket(), "socket of the service")
	fail := func(err error) {
		if err != nil {
			fmt.Fprintln(os.Stderr, "mesh:", err)
			os.Exit(1)
		}
	}
	one := func(what string) string {
		_ = f.Parse(args)
		if f.NArg() != 1 {
			fail(fmt.Errorf("please give %s: mesh %s %s", what, name, strings.ToUpper(what[strings.LastIndex(what, " ")+1:])))
		}
		return f.Arg(0)
	}
	switch name {
	case "help", "-h", "--help":
		fmt.Print(forSystem(usage))
	case "block": // early during the start of the computer, see setup_linux.go
		dir := f.String("dir", engine.DefaultDir(), "where keys and settings are kept")
		_ = f.Parse(args)
		fail(engine.BlockEarly(*dir))
	case "run": // the service itself
		dir, tunName := f.String("dir", engine.DefaultDir(), "where keys and settings are kept"), f.String("tun", "mesh0", "network interface")
		names := f.Bool("names", true, "offer names such as laptop.mesh to this system")
		_ = f.Parse(args)
		fail(service(func() error { return engine.RunDaemon(*dir, *socket, *tunName, *names) }))
	case "status":
		raw := f.Bool("json", false, "for programs")
		crypto := f.Bool("crypto", false, "how each connection is encrypted, and the public keys")
		_ = f.Parse(args)
		out, err := ask(*socket, "GET", "/status", "")
		fail(err)
		if *raw {
			fmt.Print(out)
			break
		}
		var s engine.Status
		fail(json.Unmarshal([]byte(out), &s))
		if *crypto {
			printCrypto(os.Stdout, s)
			break
		}
		printStatus(os.Stdout, s)
	case "ping":
		count := f.Int("c", 0, "stop after this many, 0: go on until Ctrl+C")
		gap := f.Duration("i", time.Second, "time between two")
		raw := f.Bool("json", false, "one JSON object per line, for programs")
		fail(ping(*socket, one("a name"), count, gap, raw))
	case "on", "off":
		_ = f.Parse(args)
		_, err := ask(*socket, "POST", "/"+name, "")
		fail(err)
	case "allow", "disallow":
		who := one("a user")
		u, err := user.Lookup(who)
		if err != nil {
			u, err = user.LookupId(who)
		}
		fail(err)
		_, err = ask(*socket, "POST", "/"+name, u.Uid)
		fail(err)
	case "log":
		lines := f.Int("n", 200, "how many of the newest lines")
		all := f.Bool("all", false, "everything that is still there, up to 16 MB")
		follow := f.Bool("f", false, "go on with new lines until Ctrl+C")
		_ = f.Parse(args)
		path := "/log?lines=" + strconv.Itoa(*lines)
		if *all {
			path = "/log?all"
		}
		out, err := ask(*socket, "GET", path, "")
		fail(err)
		fmt.Print(out)
		for last := out; *follow; {
			time.Sleep(500 * time.Millisecond)
			out, err := ask(*socket, "GET", "/log?lines=1000", "")
			fail(err)
			fmt.Print(newLines(last, out))
			last = out
		}
	case "version":
		fmt.Println(engine.Version)
	case "init":
		q := engine.InitRequest{}
		f.IntVar(&q.Port, "port", 51900, "UDP port, the one your router lets through")
		block := f.String("block", "", "external ports your provider uses for you, such as 42100-42225")
		f.StringVar(&q.Stun, "stun", "", "public server that tells your home's IPv4 address when the hub cannot find it out, or none (default "+engine.DefaultStun+")")
		old := f.String("import", "", "take over the key file of an older hub")
		devices := f.String("devices", "", "with -import: id=name=key, comma separated")
		_ = f.Parse(args)
		if *block != "" {
			lo, hi, _ := strings.Cut(*block, "-")
			var e1, e2 error
			q.BlockFrom, e1 = strconv.Atoi(lo)
			q.BlockTo, e2 = strconv.Atoi(hi)
			fail(errors.Join(e1, e2))
		}
		if *old != "" {
			b, err := os.ReadFile(*old)
			fail(err)
			q.Key = strings.TrimSpace(string(b))
			if e, err := os.ReadFile(*old + ".external"); err == nil {
				q.External = strings.TrimSpace(string(e))
			}
		}
		for _, d := range strings.Split(*devices, ",") {
			if p := strings.SplitN(d, "=", 3); len(p) == 3 {
				id, err := strconv.ParseUint(p[0], 10, 8)
				fail(err)
				q.Devices = append(q.Devices, engine.Device{ID: byte(id), Name: p[1], Key: p[2]})
			}
		}
		b, _ := json.Marshal(q)
		_, err := ask(*socket, "POST", "/init", string(b))
		fail(err)
		fmt.Println(forSystem("This computer is now the hub, its mesh address is " + engine.MeshIP(engine.HubID).String() + ".\nAdd a device with: sudo mesh add NAME"))
	case "add":
		only := f.String("only", "all", "a guest: what it may reach, such as \"media:8096 internet\"")
		days := f.Float64("days", 0, "a guest: remove it after this many days")
		n := one("a name")
		cs, err := changes(*socket, [2]string{"/add", n}, [2]string{"/access", rules(n, strings.Fields(*only), *days)})
		fail(err)
		c := cs[0]
		if err := printQR(os.Stdout, c); err == nil {
			fmt.Printf("On a phone: open sovmesh and scan this code.\n\n")
		}
		fmt.Printf(forSystem("On a computer: run this on %s:\n\n  sudo mesh join\n\nand paste this code there:\n\n  %s\n\nThe code works once, for 15 minutes.\n"), n, c)
	case "share", "use":
		_ = f.Parse(args)
		if f.NArg() != 2 {
			fail(errors.New("please say internet or home, and on or off: mesh " + name + " internet on. For a login page: mesh use internet pause"))
		}
		text := f.Arg(0) + " " + f.Arg(1)
		if name == "share" {
			_, err := change(*socket, "/share", text)
			fail(err)
			break
		}
		_, err := ask(*socket, "POST", "/use", text)
		if err != nil && text == "internet off" && mayChangeSystem() && *socket == engine.DefaultSocket() {
			// The block outlives the service. There must be a way out without it.
			if c, e := net.Dial("unix", *socket); e != nil {
				fail(engine.OpenUp(engine.DefaultDir()))
				fmt.Println("The service does not run. The block is removed and the internet goes the usual way.")
				break
			} else {
				c.Close()
			}
		}
		fail(err)
	case "wake", "services":
		n := one(map[string]string{"wake": "a name", "services": "on or off"}[name])
		_, err := ask(*socket, "POST", "/"+name, n)
		fail(err)
		if name == "wake" {
			fmt.Println("The signal is sent. A computer needs up to a minute to start.")
		}
	case "check":
		raw := f.Bool("json", false, "for programs")
		_ = f.Parse(args)
		out, err := ask(*socket, "GET", "/check", "")
		fail(err)
		if *raw {
			fmt.Print(out)
			break
		}
		var all []engine.Finding
		fail(json.Unmarshal([]byte(out), &all))
		for _, x := range all {
			fmt.Println(strings.TrimRight(map[string]string{"good": "+ ", "info": "  ", "bad": "! "}[x.Level]+x.Title+". "+x.Text, " "))
			if x.Fix != "" {
				fmt.Println("    What to do: " + x.Fix)
			}
		}
	case "report":
		_ = f.Parse(args)
		out, err := ask(*socket, "GET", "/report", "")
		fail(err)
		fmt.Print(out)
	case "send":
		_ = f.Parse(args)
		if f.NArg() < 2 {
			fail(errors.New("please give a device and a file: mesh send NAME FILE..."))
		}
		fail(sendFiles(*socket, f.Arg(0), f.Args()[1:]))
	case "files":
		raw := f.Bool("json", false, "for programs")
		_ = f.Parse(args)
		if *raw {
			out, err := ask(*socket, "GET", "/files", "")
			fail(err)
			fmt.Print(out)
			break
		}
		all, err := listFiles(*socket)
		fail(err)
		printFiles(all)
	case "get":
		dir, keep := f.String("d", ".", "folder for the files"), f.Bool("keep", false, "leave them in the service too")
		_ = f.Parse(args)
		fail(getFiles(*socket, *dir, f.Args(), *keep))
	case "access":
		days := f.Float64("days", 0, "remove the device after this many days, 0: never")
		_ = f.Parse(args)
		if f.NArg() == 0 {
			fail(errors.New("please give the name of a device: mesh access NAME all|none|TARGETS"))
		}
		if f.NArg() == 1 && *days == 0 {
			out, err := ask(*socket, "GET", "/status", "")
			fail(err)
			var s engine.Status
			fail(json.Unmarshal([]byte(out), &s))
			i := slices.IndexFunc(s.Devices, func(d engine.DeviceStatus) bool { return d.Name == f.Arg(0) })
			if i < 0 {
				fail(errors.New("there is no device called " + f.Arg(0)))
			}
			if !s.Admin {
				fail(errors.New("only the hub and devices that manage the mesh know this"))
			}
			fmt.Println(cmp.Or(s.Devices[i].Access, "all"))
			break
		}
		words := f.Args()[1:]
		if len(words) == 0 {
			words = []string{"all"}
		}
		_, err := change(*socket, "/access", rules(f.Arg(0), words, *days))
		fail(err)
		fmt.Println("Saved. It counts from now on, on all devices within about a second.")
	case "stun":
		_ = f.Parse(args)
		if f.NArg() == 0 {
			out, err := ask(*socket, "GET", "/status", "")
			fail(err)
			var s engine.Status
			fail(json.Unmarshal([]byte(out), &s))
			if s.Stun == "" {
				fail(errors.New("only the hub asks such a server"))
			}
			fmt.Println(s.Stun)
			break
		}
		_, err := ask(*socket, "POST", "/stun", f.Arg(0))
		fail(err)
	case "pin":
		no := f.Bool("remove", false, "take the PIN away, then only the hub can manage the mesh")
		_ = f.Parse(args)
		if *no {
			_, err := ask(*socket, "POST", "/pin", "")
			fail(err)
			fmt.Println("No PIN any more. Only this computer can manage the mesh now.")
			break
		}
		p, err := readPin("New PIN, 6 to 12 digits: ")
		fail(err)
		if term.IsTerminal(int(os.Stdin.Fd())) {
			again, err := readPin("Once more: ")
			fail(err)
			if p != again {
				fail(errors.New("the two PINs are different, nothing was changed"))
			}
		}
		if p == "" {
			fail(errors.New("a PIN has 6 to 12 digits"))
		}
		_, err = ask(*socket, "POST", "/pin", p)
		fail(err)
		fmt.Println("Saved. Devices that you allow with \"mesh admin NAME\" need it to add, rename or remove devices.")
	case "admin":
		no := f.Bool("remove", false, "take the right back")
		_ = f.Parse(args)
		if f.NArg() == 0 {
			fail(errors.New("please give the names of the devices: mesh admin NAME..."))
		}
		for _, n := range f.Args() {
			path, says := "/admin", " may add, remove and rename devices now."
			if *no {
				path, says = "/noadmin", " can no longer manage the mesh."
			}
			_, err := ask(*socket, "POST", path, n)
			fail(err)
			fmt.Println(n + says)
		}
		var s engine.Status
		if out, err := ask(*socket, "GET", "/status", ""); err == nil && json.Unmarshal([]byte(out), &s) == nil && !s.PinSet && !*no {
			fmt.Println(forSystem("They need a PIN for it. Set one now: sudo mesh pin"))
		}
	case "remove":
		n := one("a name")
		_, err := change(*socket, "/remove", n)
		fail(err)
		fmt.Println(n + " can no longer connect.")
	case "rename":
		_ = f.Parse(args)
		if f.NArg() != 2 {
			fail(errors.New("please give both names: mesh rename OLD NEW"))
		}
		_, err := change(*socket, "/rename", f.Arg(0)+" "+f.Arg(1))
		fail(err)
		fmt.Println("It can be reached as " + f.Arg(1) + ".mesh now.")
	case "apply-update": // called by the system as root, see setup_linux.go
		show := f.Bool("show", false, "open the window afterwards, a person waits for it")
		_ = f.Parse(args)
		fail(applyUpdate(*socket, *show))
	case "update":
		_ = f.Parse(args)
		fail(update(*socket, f.Arg(0)))
	case "apply-names": // called by the system as root, see setup_linux.go
		fail(engine.ApplyHosts("/run/mesh/hosts", engine.HostsFile()))
	case "join":
		// Asking is better than an argument, because others on this computer can
		// see the arguments of a command.
		_ = f.Parse(args)
		text := f.Arg(0)
		if f.NArg() == 0 {
			fmt.Fprint(os.Stderr, "Paste the code and press Enter: ")
			_, _ = fmt.Scanln(&text)
		}
		_, err := ask(*socket, "POST", "/join", text)
		fail(err)
		fmt.Println("Joined.")
		var s engine.Status
		for first := true; ; first = false {
			out, err := ask(*socket, "GET", "/status", "")
			fail(err)
			s = engine.Status{}
			fail(json.Unmarshal([]byte(out), &s))
			if !s.Starting {
				break
			}
			if first {
				fmt.Println("Setting up the network. The first time this can take some minutes.")
			}
			time.Sleep(time.Second)
		}
		if s.Problem != "" {
			fail(errors.New(s.Problem))
		}
		fmt.Println("The mesh address of this device is " + s.Address + ".")
	case "leave":
		_ = f.Parse(args)
		_, err := ask(*socket, "POST", "/leave", "")
		fail(err)
		fmt.Println(forSystem("This computer has left the mesh. Also run on the hub: sudo mesh remove NAME"))
	case "install", "uninstall":
		manager := f.String("manager", "", "install: this user may manage the mesh without sudo")
		names := f.Bool("names", namesNow(), "write names such as laptop.mesh to the hosts file")
		in := f.Bool("allow-incoming", false, "let your other devices reach the services on this computer (firewalld or the Windows firewall), =false takes it back")
		purge := f.Bool("purge", false, "uninstall: delete keys and settings too")
		show := f.Bool("show", false, "only show what would be done")
		_ = f.Parse(args)
		given := false
		f.Visit(func(o *flag.Flag) { given = given || o.Name == "allow-incoming" })
		if !given {
			in = nil // leave it as it is
		}
		fail(setup(name == "install", in, *purge, *show, *names))
		if name == "install" && *manager != "" && !*show {
			u, err := user.Lookup(*manager)
			fail(err)
			for range 50 { // the service has just been started
				if _, err = ask(*socket, "POST", "/allow", u.Uid); err == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			fail(err)
		}
	case "genkey":
		engine.Genkey(one("a file"))
	case "hub", "node": // in the foreground, for tests and special cases
		key, port := f.String("key", "", "private key file, see mesh genkey"), f.Int("port", 51900, "hub: UDP port")
		lo, hi := f.Int("block-from", 0, "hub: first external port the provider uses"), f.Int("block-to", 0, "hub: last one")
		devices := f.String("devices", "", "hub: id=name=public key, comma separated")
		state := f.String("state", "", "node: state file (JSON)")
		iface := f.String("iface", "", "node: use only this network interface to reach the others")
		only := f.String("only", "", "node: offer only one kind of direct path: v4, v6, lan or none")
		tunName := f.String("tun", "", "network interface for apps, created if it does not exist. Empty: none, only built-in tests")
		status := f.String("status", "", "node: serve the status on this local address")
		_ = f.Parse(args)
		if name == "hub" {
			engine.RunHub(*key, *devices, *tunName, *port, *lo, *hi)
		} else {
			engine.RunNode(*key, *state, *iface, *tunName, *only, *status)
		}
	default:
		fmt.Fprint(os.Stderr, forSystem(usage))
		os.Exit(2)
	}
}

// newLines returns what now has after the last line of old.
func newLines(old, now string) string {
	old = strings.TrimRight(old, "\n")
	last := old[strings.LastIndex(old, "\n")+1:]
	if i := strings.LastIndex(now, last); last != "" && i >= 0 {
		return strings.TrimLeft(now[i+len(last):], "\n")
	}
	return now
}

// printCrypto is for people who want to know exactly. The values are those of
// WireGuard and of engine/quantum.go.
func printCrypto(w io.Writer, s engine.Status) {
	if s.Role == "none" {
		printStatus(w, s)
		return
	}
	fmt.Fprint(w, `protocol       WireGuard, Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s
data           ChaCha20-Poly1305, 256 bit keys
key exchange   X25519, new keys about every 2 minutes while there is traffic
hash           BLAKE2s, HKDF
pq             ML-KEM-768 (FIPS 203), as preshared key, renewed about every hour

`)
	fmt.Fprintf(w, "this device    %s\n", s.Key)
	all := s.Devices
	if s.Hub != nil {
		all = append([]engine.DeviceStatus{*s.Hub}, all...)
	}
	for _, d := range all {
		if d.Handshake == 0 {
			continue // not connected
		}
		pq, way := "without pq", d.State
		if d.Quantum {
			pq = "with pq"
		}
		if d.State == "through the hub" {
			way += ", which can read it"
		}
		fmt.Fprintf(w, "%-14s %s\n               %s, %s, handshake %d s ago\n", d.Name, d.Key, pq, way, max(0, time.Now().Unix()-d.Handshake))
	}
}

func printStatus(w io.Writer, s engine.Status) {
	switch s.Role {
	case "none":
		if s.Problem != "" {
			fmt.Fprintf(w, "The network could not be set up: %s\nSee: mesh log\n", s.Problem)
			return
		}
		if s.Starting {
			fmt.Fprintln(w, "Setting up the network. The first time this can take some minutes on Windows.")
			return
		}
		if s.Off {
			fmt.Fprintf(w, "This device is %s, switched off. Turn it on with: mesh on\n", s.Address)
			return
		}
		fmt.Fprintln(w, "This computer is not in a mesh yet. See: mesh help")
		return
	case "hub":
		fmt.Fprintf(w, "This computer is the hub, %s\n", s.Address)
	default:
		state := "hub not reachable, direct connections go on"
		if s.HubOK {
			state = "connected to the hub"
		}
		fmt.Fprintf(w, "This device is %s, %s\n", s.Address, state)
	}
	for _, p := range s.Services {
		scheme := "http"
		if p.TLS {
			scheme = "https"
		}
		defer fmt.Fprintf(w, "  %-28s %s://%s:%d\n", p.Name, scheme, p.Address, p.Port)
	}
	all := s.Devices
	if s.Hub != nil {
		all = append([]engine.DeviceStatus{*s.Hub}, all...)
	}
	for _, d := range all {
		state := d.State
		if d.RTTms > 0 {
			state += fmt.Sprintf(", %d ms", d.RTTms)
		}
		if d.LastSeen > 0 {
			state += ", last seen " + time.Unix(d.LastSeen, 0).Format("2 Jan 15:04")
		}
		about := strings.Trim(d.Host+", "+d.OS, ", ")
		if d.Version != "" && d.Version != engine.Version {
			about += ", version " + d.Version
		}
		if d.Quantum {
			state += ", pq"
		}
		if d.Access != "" {
			about += ", may reach: " + d.Access
		}
		if d.Ends > 0 {
			about += ", until " + time.Unix(d.Ends, 0).Format("2 Jan 15:04")
		}
		fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("  %-14s %-12s %-24s %s", d.Name, d.Address, state, about), " "))
	}
}

// ping prints one line for each answer and a summary at the end.
func ping(socket, to string, count *int, gap *time.Duration, raw *bool) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	var got []float64
	sent := 0
	for more := true; more; {
		out, err := ask(socket, "GET", "/ping?to="+url.QueryEscape(to), "")
		var p engine.Pong
		if err == nil {
			err = json.Unmarshal([]byte(out), &p)
		} else if err.Error() != "no answer" {
			return err
		}
		sent++
		switch {
		case *raw && err != nil:
			fmt.Println(`{"error":"no answer"}`)
		case *raw:
			fmt.Println(out)
		case err != nil:
			fmt.Println("no answer")
		default:
			way := "through the hub"
			if p.Direct {
				way = "direct"
			}
			fmt.Printf("%8.1f ms  %-16s %s\n", p.MS, way, strings.Repeat("▪", min(60, 1+int(p.MS/5))))
		}
		if err == nil {
			got = append(got, p.MS)
		}
		if sent == *count {
			break
		}
		select {
		case <-stop:
			more = false
		case <-time.After(*gap):
		}
	}
	if !*raw && len(got) > 0 {
		slices.Sort(got)
		fmt.Printf("%d of %d answered, fastest %.1f, median %.1f, slowest %.1f ms\n", len(got), sent, got[0], got[len(got)/2], got[len(got)-1])
	}
	if len(got) == 0 {
		return errors.New(to + " did not answer")
	}
	return nil
}

// printQR draws two rows of the code in each line, always dark on white, so it
// can be scanned from dark terminals too.
func printQR(w io.Writer, text string) error {
	q, err := qr.Encode(text, qr.L)
	if err != nil {
		return err
	}
	const border = 3
	for y := -border; y < q.Size+border; y += 2 {
		line := "\x1b[30;107m"
		for x := -border; x < q.Size+border; x++ {
			switch up, down := q.Black(x, y), q.Black(x, y+1); {
			case up && down:
				line += "█"
			case up:
				line += "▀"
			case down:
				line += "▄"
			default:
				line += " "
			}
		}
		fmt.Fprintln(w, line+"\x1b[0m")
	}
	return nil
}

func main() {
	if len(os.Args) < 2 {
		fmt.Print(forSystem(usage))
		return
	}
	command(os.Args[1], os.Args[2:])
}
