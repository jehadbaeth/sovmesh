package engine

import "os"

// BlockEarly has nothing to do: Windows keeps our filters over a restart.
func BlockEarly(string) error { return nil }

// The rights come from the folder, see PreparePlace.
func sameOwner(string, os.FileInfo) error { return nil }
