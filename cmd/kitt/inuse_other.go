//go:build !windows

package main

// inUse is Windows' alone: elsewhere an open file can be read and replaced.
func inUse(error) bool { return false }
