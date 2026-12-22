package main

import (
	"errors"
	"syscall"
)

// inUse: another process has the file open, or is replacing it right now
// (access denied, sharing violation, lock violation).
func inUse(err error) bool {
	var code syscall.Errno
	return errors.As(err, &code) && (code == 5 || code == 32 || code == 33)
}
