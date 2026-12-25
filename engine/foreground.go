package engine

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/curve25519"
)

func readKey(path string) []byte {
	k := must(base64.StdEncoding.DecodeString(strings.TrimSpace(string(must(os.ReadFile(path))))))
	if len(k) != 32 {
		log.Fatal("bad key file")
	}
	return k
}

// Genkey makes a private key, unless the file exists, and prints its public key.
func Genkey(path string) {
	k := make([]byte, 32)
	must(rand.Read(k))
	k[0], k[31] = k[0]&248, k[31]&127|64
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if os.IsExist(err) {
		k = readKey(path)
	} else {
		must(f, err)
		must(fmt.Fprintln(f, base64.StdEncoding.EncodeToString(k)))
		_ = f.Close()
	}
	fmt.Println(base64.StdEncoding.EncodeToString(must(curve25519.X25519(k, curve25519.Basepoint))))
}

// RunHub is a hub in the foreground, with all settings given as flags.
func RunHub(key, devices, tunName string, port, lo, hi int) {
	s, h, err := startHub(readKey(key), devices, tunName, port)
	if err != nil {
		log.Fatal(err)
	}
	holdHub(s, h, func() string { return DefaultStun }, key+".external", port, lo, hi)
	if s.net != nil {
		go s.echo()
	}
	log.Print("READY")
	for f0, d0 := uint64(0), uint64(0); ; time.Sleep(10 * time.Second) {
		if f, d := s.route.forwarded.Load(), s.route.dropped.Load(); f != f0 || d != d0 {
			log.Printf("forwarded %d packets, dropped %d", f-f0, d-d0)
			f0, d0 = f, d
		}
	}
}

// RunNode is a device in the foreground.
func RunNode(key, file, iface, tunName, only, status string) {
	var st nodeState
	if err := json.Unmarshal(must(os.ReadFile(file)), &st); err != nil {
		log.Fatal(err)
	}
	n, err := startNode(readKey(key), st, file, iface, tunName, only, nil)
	if err != nil {
		log.Fatal(err)
	}
	if n.net != nil {
		go n.serveMesh()
	}
	log.Print("READY")
	if status == "" {
		select {}
	}
	log.Fatal(n.serveStatus(status))
}
