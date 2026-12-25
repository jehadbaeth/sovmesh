//go:build !linux

package main

import "errors"

func setup(_, _, _, _, _ bool) error {
	return errors.New("the service is not available on this system yet")
}
