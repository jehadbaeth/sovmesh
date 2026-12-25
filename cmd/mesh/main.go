package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/jehadbaeth/homemesh/engine"
	"io"
	"net"
	"net/http"
	"os"
	"rsc.io/qr"
	"strconv"
	"strings"
	"time"
)

const usage = `mesh connects your own devices, without anybody else's server.

  mesh status               show this computer and the other devices
  sudo mesh install         set up the background service on this computer
  sudo mesh uninstall       remove it again

On the computer that is always on:
  sudo mesh init            make it the hub, the meeting point of all devices
  sudo mesh add NAME        get a one-time code for a new device
  sudo mesh remove NAME     shut a device out

On every other device:
  sudo mesh join CODE       join with the code
  sudo mesh leave           leave the mesh and delete its key here

For special cases, in the foreground: mesh run, mesh hub, mesh node, mesh genkey.
Every command explains its options with -h.
`

func ask(socket, method, path, body string) (string, error) {
	c := http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}}
	r, err := http.NewRequest(method, "http://mesh"+path, strings.NewReader(body))
	if err != nil {
		return "", err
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

func command(name string, args []string) {
	f := flag.NewFlagSet("mesh "+name, flag.ExitOnError)
	socket := f.String("socket", "/run/mesh/mesh.sock", "socket of the service")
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
		fmt.Print(usage)
	case "run": // the service itself
		dir, tunName := f.String("dir", "/var/lib/mesh", "where keys and settings are kept"), f.String("tun", "mesh0", "network interface")
		_ = f.Parse(args)
		fail(engine.RunDaemon(*dir, *socket, *tunName))
	case "status":
		raw := f.Bool("json", false, "for programs")
		_ = f.Parse(args)
		out, err := ask(*socket, "GET", "/status", "")
		fail(err)
		if *raw {
			fmt.Print(out)
			break
		}
		var s engine.Status
		fail(json.Unmarshal([]byte(out), &s))
		printStatus(os.Stdout, s)
	case "init":
		q := engine.InitRequest{}
		f.IntVar(&q.Port, "port", 51900, "UDP port, the one your router lets through")
		block := f.String("block", "", "external ports your provider uses for you, such as 42100-42225")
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
		fmt.Println("This computer is now the hub, its mesh address is " + engine.MeshIP(engine.HubID).String() + ".\nAdd a device with: sudo mesh add NAME")
	case "add":
		n := one("a name")
		c, err := ask(*socket, "POST", "/add", n)
		fail(err)
		if err := printQR(os.Stdout, c); err == nil {
			fmt.Printf("On a phone: open homemesh and scan this code.\n\n")
		}
		fmt.Printf("On a computer: run this on %s:\n\n  sudo mesh join %s\n\nThe code works once, for 15 minutes.\n", n, c)
	case "remove":
		n := one("a name")
		_, err := ask(*socket, "POST", "/remove", n)
		fail(err)
		fmt.Println(n + " can no longer connect.")
	case "join":
		_, err := ask(*socket, "POST", "/join", one("the code"))
		fail(err)
		fmt.Println("Joined.")
		out, err := ask(*socket, "GET", "/status", "")
		fail(err)
		var s engine.Status
		fail(json.Unmarshal([]byte(out), &s))
		fmt.Println("The mesh address of this device is " + s.Address + ".")
	case "leave":
		_ = f.Parse(args)
		_, err := ask(*socket, "POST", "/leave", "")
		fail(err)
		fmt.Println("This computer has left the mesh. Also run on the hub: sudo mesh remove NAME")
	case "install", "uninstall":
		in := f.Bool("allow-incoming", false, "let your other devices reach the services on this computer (firewalld)")
		purge := f.Bool("purge", false, "uninstall: delete keys and settings too")
		show := f.Bool("show", false, "only show what would be done")
		_ = f.Parse(args)
		fail(setup(name == "install", *in, *purge, *show))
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
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func printStatus(w io.Writer, s engine.Status) {
	switch s.Role {
	case "none":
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
	for _, d := range s.Devices {
		fmt.Fprintf(w, "  %-20s %-12s %s\n", d.Name, d.Address, d.State)
	}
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
		fmt.Print(usage)
		return
	}
	command(os.Args[1], os.Args[2:])
}
