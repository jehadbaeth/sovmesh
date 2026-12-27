package engine

// BlockEarly closes everything before the computer gets a network, if its
// internet goes through home. The service then opens the way through the mesh.
func BlockEarly(dir string) error { return blockEarly(dir, func() error { return block("mesh0", 0) }) }
