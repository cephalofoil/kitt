//go:build windows

package main

import (
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

// setRawCmdLine hands cmd.exe the line exactly as written; Go's own argument
// quoting would escape the quotes inside it.
func setRawCmdLine(cmd *exec.Cmd, line string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
}

// detach starts a process in a hidden console of its own and its own process
// group, so it outlives the terminal it was started from (kitt serve, the
// phone's relay). Not DETACHED_PROCESS: a process with no console at all makes
// Windows open a new console window, a Windows Terminal, for every console
// program it runs (git, gh, herdr-app), and kitt serve runs them all the time.
// The children inherit this hidden console instead.
func detach(cmd *exec.Cmd) {
	const createNoWindow, newProcessGroup = 0x08000000, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow | newProcessGroup, HideWindow: true}
}

// processAlive reports whether a process with this pid is still running.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const queryLimitedInformation = 0x1000
	const stillActive = 259
	handle, err := syscall.OpenProcess(queryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return false
	}
	return code == stillActive
}

// parentOf is the pid of a process's parent, read from a snapshot of all
// processes, or 0. Windows keeps a parent's pid after it ended; the caller
// checks that it is alive.
func parentOf(pid int) int {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer syscall.CloseHandle(snap)
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snap, &entry); err == nil; err = syscall.Process32Next(snap, &entry) {
		if int(entry.ProcessID) == pid {
			return int(entry.ParentProcessID)
		}
	}
	return 0
}

// holdLock opens path for this process alone: a second opener (another kitt
// serve) fails until this one exits, when Windows closes the handle itself.
func holdLock(path string) (func(), error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { _ = syscall.CloseHandle(h) }, nil
}

var (
	user32              = syscall.NewLazyDLL("user32.dll")
	findWindowEx        = user32.NewProc("FindWindowExW")
	getWindowText       = user32.NewProc("GetWindowTextW")
	getWindowProcess    = user32.NewProc("GetWindowThreadProcessId")
	isWindowVisibleProc = user32.NewProc("IsWindowVisible")
)

// appWindows says whether a program (its file name) runs, and the titles of its
// visible windows.
func appWindows(exe string) (running bool, titles []string) {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, nil
	}
	defer syscall.CloseHandle(snap)
	pids := map[uint32]bool{}
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snap, &entry); err == nil; err = syscall.Process32Next(snap, &entry) {
		if strings.EqualFold(syscall.UTF16ToString(entry.ExeFile[:]), exe) {
			pids[entry.ProcessID] = true
		}
	}
	if len(pids) == 0 {
		return false, nil
	}
	for window := uintptr(0); ; {
		window, _, _ = findWindowEx.Call(0, window, 0, 0)
		if window == 0 {
			return true, titles
		}
		var pid uint32
		_, _, _ = getWindowProcess.Call(window, uintptr(unsafe.Pointer(&pid)))
		if visible, _, _ := isWindowVisibleProc.Call(window); visible == 0 || !pids[pid] {
			continue
		}
		var title [256]uint16
		_, _, _ = getWindowText.Call(window, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
		titles = append(titles, syscall.UTF16ToString(title[:]))
	}
}
