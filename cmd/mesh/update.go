package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/jehadbaeth/sovmesh/engine"
)

func statusOf(socket string) (*engine.Status, error) {
	out, err := ask(socket, "GET", "/status", "")
	if err != nil {
		return nil, err
	}
	s := &engine.Status{}
	return s, json.Unmarshal([]byte(out), s)
}

// update installs the newest version and tells how it goes, or changes what
// happens with new versions.
func update(socket, what string) error {
	switch what {
	case "off", "tell", "install":
		_, err := ask(socket, "POST", "/update", what)
		return err
	case "":
	case "check":
		if _, err := ask(socket, "POST", "/update", what); err != nil {
			return err
		}
	default:
		return errors.New("please say nothing, check, off, tell or install")
	}
	s, err := statusOf(socket)
	if err != nil {
		return err
	}
	if what == "check" {
		if s.Updates == nil || s.Updates.Version == "" {
			fmt.Printf("Version %s is the newest one.\n", s.Me.Version)
		} else {
			fmt.Printf("Version %s is there, this is %s. To install it: mesh update\n", s.Updates.Version, s.Me.Version)
		}
		return nil
	}
	before := s.Me.Version
	if _, err := ask(socket, "POST", "/update", "now"); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		fmt.Println("The setup program ends this command in the middle. A minute later, mesh version shows whether it has worked.")
	}
	started, last, quiet := false, "", 0
	begin := time.Now()
	for time.Since(begin) < time.Hour {
		time.Sleep(300 * time.Millisecond)
		s, err := statusOf(socket)
		if err != nil || s.Updates == nil { // it is being replaced
			continue
		}
		u := s.Updates
		if u.Step != "" {
			started, quiet = true, 0
			if u.Step != last {
				last = u.Step
				fmt.Println(last + " ...")
			}
			continue
		}
		if !started && time.Since(begin) < 20*time.Second && s.Me.Version == before && u.Time < begin.Unix() {
			continue
		}
		if quiet++; u.Why == "" && s.Me.Version == before && quiet < 10 { // one empty answer is no end yet
			continue
		}
		switch {
		case s.Me.Version != before:
			fmt.Printf("Version %s runs now, before it was %s.\n", s.Me.Version, before)
			return nil
		case u.Why != "":
			return errors.New(u.Why)
		default:
			return errors.New("the update has not started. The log of the system may say why: journalctl -u mesh-update")
		}
	}
	return errors.New("this takes too long. The update goes on, mesh status shows the version")
}
