//go:build !linux && !windows && !darwin

package main

import "errors"

func mayChangeSystem() bool { return false }

func service(run func() error) error { return run() }

func setup(_ bool, _ *bool, _, _, _ bool) error {
	return errors.New("the service is not available on this system yet")
}
