// Signs the list of files of a release, so that devices can trust an update.
//
//	go run ./packaging/sign new          prints a new key, the secret half first
//	go run ./packaging/sign DIR VERSION  writes the list and its signature into
//	                                     DIR, with the secret half in UPDATE_KEY
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jehadbaeth/sovmesh/engine"
)

func run(args []string) error {
	b64 := base64.StdEncoding
	if len(args) == 1 && args[0] == "new" {
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		fmt.Println(b64.EncodeToString(key.Seed()))
		fmt.Println(b64.EncodeToString(pub))
		return nil
	}
	if len(args) != 2 {
		return errors.New("please give a folder and a version, or new")
	}
	seed, err := b64.DecodeString(os.Getenv("UPDATE_KEY"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("UPDATE_KEY is missing or damaged")
	}
	r := engine.Release{Version: args[1], Files: map[string]engine.ReleaseFile{}}
	es, err := os.ReadDir(args[0])
	if err != nil {
		return err
	}
	for _, e := range es {
		if e.Name() == engine.ReleaseList || e.Name() == engine.ReleaseSign {
			continue
		}
		b, err := os.ReadFile(filepath.Join(args[0], e.Name()))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		r.Files[e.Name()] = engine.ReleaseFile{Size: int64(len(b)), SHA256: hex.EncodeToString(sum[:])}
	}
	list, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	sign := engine.SignRelease(ed25519.NewKeyFromSeed(seed), list)
	// With the key that the program knows, or no device would take the update.
	if _, err := engine.OpenRelease(list, sign); err != nil {
		return fmt.Errorf("the key does not fit to the one in engine/release.go: %w", err)
	}
	return errors.Join(os.WriteFile(filepath.Join(args[0], engine.ReleaseList), list, 0o644), os.WriteFile(filepath.Join(args[0], engine.ReleaseSign), []byte(sign+"\n"), 0o644))
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
