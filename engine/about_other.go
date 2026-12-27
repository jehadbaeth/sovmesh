//go:build !windows && !darwin

package engine

func systemName() string { return "" }
