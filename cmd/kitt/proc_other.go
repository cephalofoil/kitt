//go:build !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// parentOf is the pid of a process's parent, as ps sees it, or 0.
func parentOf(pid int) int {
	out, err := run("", "ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0
	}
	parent, _ := strconv.Atoi(strings.TrimSpace(out))
	return parent
}

func setRawCmdLine(cmd *exec.Cmd, line string) {}

// detach starts a process in a session of its own, so it outlives the terminal
// it was started from (the phone's relay).
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// processAlive reports whether a process with this pid exists. A process of
// another user answers EPERM: it exists all the same.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// holdLock takes an exclusive lock on path for this process: a second taker
// (another kitt serve) fails until this one exits, when the lock goes with it.
func holdLock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// appWindows is for Windows only (openLinearApp); elsewhere nothing asks.
func appWindows(string) (running bool, titles []string) { return true, nil }
