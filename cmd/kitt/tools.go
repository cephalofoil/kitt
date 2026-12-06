package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// The herdr app installs its programs into its own folders and does not put
// them on PATH (on Windows: %LOCALAPPDATA%\Programs\herdr-app\herdr-app.exe and
// ...\herdr-core\hc.exe). kitt finds them there too, so a shell that never had
// them on PATH still drives the app.

// installedAt lists where the herdr app puts a program, by platform.
func installedAt(name string) []string {
	exe := name
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			switch name {
			case "herdr-app":
				dirs = append(dirs, filepath.Join(local, "Programs", "herdr-app"))
			case "hc", "herdr-core":
				dirs = append(dirs, filepath.Join(local, "Programs", "herdr-core"))
			}
		}
	case "darwin":
		dirs = append(dirs, "/Applications/Herdr.app/Contents/MacOS", "/Applications/Herdr.app/Contents/Resources/bin")
	}
	var out []string
	for _, dir := range dirs {
		out = append(out, filepath.Join(dir, exe))
	}
	return out
}

// tool is the program to run for name: on PATH, else where the herdr app
// installs it, else the bare name (which then fails as it always did).
func tool(name string) string {
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	for _, path := range installedAt(name) {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return name
}

// hasTool says whether tool(name) finds a program.
func hasTool(name string) bool {
	path := tool(name)
	if path == name {
		_, err := exec.LookPath(name)
		return err == nil
	}
	return true
}

// toolPath is where tool(name) found the program, or "" when it found none.
func toolPath(name string) string {
	if !hasTool(name) {
		return ""
	}
	if path := tool(name); path != name {
		return path
	}
	path, _ := exec.LookPath(name)
	return path
}
