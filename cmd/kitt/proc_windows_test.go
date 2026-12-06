//go:build windows

package main

import (
	"os/exec"
	"testing"
)

// kitt serve runs git, gh and herdr-app every few seconds. Started without any
// console (DETACHED_PROCESS), each of those made Windows open a terminal window
// of its own: windows without end, until the machine was restarted. detach must
// give it a hidden console its children share, and never none.
func TestDetachKeepsAHiddenConsole(t *testing.T) {
	const detachedProcess, createNoWindow, newProcessGroup = 0x00000008, 0x08000000, 0x00000200
	cmd := exec.Command("kitt", "serve")
	detach(cmd)
	attr := cmd.SysProcAttr
	if attr == nil {
		t.Fatal("detach set no process attributes")
	}
	if attr.CreationFlags&detachedProcess != 0 {
		t.Error("DETACHED_PROCESS: every console program kitt serve runs would open a window")
	}
	if attr.CreationFlags&createNoWindow == 0 {
		t.Error("CREATE_NO_WINDOW is missing: kitt serve needs a hidden console of its own")
	}
	if attr.CreationFlags&newProcessGroup == 0 {
		t.Error("CREATE_NEW_PROCESS_GROUP is missing: ctrl-c in the terminal it came from would end it")
	}
	if !attr.HideWindow {
		t.Error("HideWindow is off")
	}
}
