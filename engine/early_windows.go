package engine

import "errors"

var errNoBlock = errors.New("on Windows there is no block")

func BlockEarly(string) error { return errNoBlock }
func OpenUp(string) error     { return errNoBlock }
