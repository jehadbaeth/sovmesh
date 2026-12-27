//go:build !linux

package main

import "errors"

func applyUpdate(string) error { return errors.New("this does not work on this system yet") }
