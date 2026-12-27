//go:build !linux

package engine

import "errors"

var updateStateFile = ""

func canUpdate() bool    { return false }
func startUpdate() error { return errors.New("this does not work on this system yet") }
