package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// On Windows an Android build of React Native's C++ fails with "Filename
// longer than 260 characters": CMake puts the source's whole path inside each
// object's path, and the ninja the Android SDK's CMake 3.22.1 ships (1.10)
// cannot reach past MAX_PATH. ninja 1.12 can, where Windows allows long paths.
// A short checkout alone is not enough: the codegen paths of a library such as
// react-native-gesture-handler pass the limit by themselves.
//
// kitt leaves the SDK alone. It keeps a copy of the SDK's CMake with a ninja
// that can (found on the machine) in its client folder, and points the build
// checkout's android/local.properties at it (cmake.dir).

var ninjaVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// ninjaVersion is a ninja binary's version as major*100+minor, 0 when it does not run.
var ninjaVersion = func(path string) int {
	out, err := runTimeout("", 10*time.Second, path, "--version")
	if err != nil {
		return 0
	}
	return parseNinjaVersion(out)
}

func parseNinjaVersion(out string) int {
	m := ninjaVersionRe.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major*100 + minor
}

const longPathNinja = 112 // 1.12

func androidSDK() string {
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if dir := os.Getenv(key); dir != "" {
			return dir
		}
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk")
}

// sdkCMake is the SDK's CMake a build uses: 3.22.1, the Android Gradle
// plugin's default, when it is there, else the newest.
func sdkCMake(sdk string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(sdk, "cmake"))
	var versions []string
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				versions = append(versions, entry.Name())
			}
		}
	}
	if len(versions) == 0 {
		return "", fail("no CMake in the Android SDK (%s): install it in Android Studio's SDK Manager, SDK Tools", sdk)
	}
	sort.Strings(versions)
	pick := versions[len(versions)-1]
	for _, v := range versions {
		if v == "3.22.1" {
			pick = v
		}
	}
	return filepath.Join(sdk, "cmake", pick), nil
}

// ninjaCandidates are the ninja binaries on the machine, besides the SDK CMake's own.
var ninjaCandidates = func(sdk string) []string {
	var found []string
	if path := os.Getenv("KITT_NINJA"); path != "" {
		found = append(found, path)
	}
	if path, err := exec.LookPath("ninja"); err == nil {
		found = append(found, path)
	}
	for _, programs := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		if programs == "" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(programs, "Microsoft Visual Studio", "*", "*", "Common7", "IDE", "CommonExtensions", "Microsoft", "CMake", "Ninja", "ninja.exe"))
		found = append(found, matches...)
	}
	matches, _ := filepath.Glob(filepath.Join(sdk, "cmake", "*", "bin", "ninja.exe"))
	return append(found, matches...)
}

// longPathCMake is a CMake folder whose ninja can build past MAX_PATH: the
// SDK's own when its ninja can, else kitt's copy of it with one that can.
func longPathCMake(kittRoot string) (string, error) {
	sdk := androidSDK()
	cmake, err := sdkCMake(sdk)
	if err != nil {
		return "", err
	}
	own := filepath.Join(cmake, "bin", "ninja.exe")
	have := ninjaVersion(own)
	if have >= longPathNinja {
		return cmake, nil
	}
	copy := filepath.Join(kittRoot, "cmake", filepath.Base(cmake))
	if ninjaVersion(filepath.Join(copy, "bin", "ninja.exe")) >= longPathNinja {
		return copy, nil
	}
	best, bestVersion := "", 0
	for _, path := range ninjaCandidates(sdk) {
		if v := ninjaVersion(path); v > bestVersion {
			best, bestVersion = path, v
		}
	}
	if bestVersion < longPathNinja {
		return "", fail("the Android SDK's CMake %s ships ninja %d.%d, which cannot build React Native's C++ past 260 characters on Windows, "+
			"and no ninja 1.12 or newer is on this machine: install Visual Studio's \"C++ CMake tools for Windows\", put ninja 1.12+ on PATH, or name one in KITT_NINJA",
			filepath.Base(cmake), have/100, have%100)
	}
	_ = os.RemoveAll(copy)
	if err := copyDir(cmake, copy); err != nil {
		return "", fail("copying the SDK's CMake to %s: %v", copy, err)
	}
	data, err := os.ReadFile(best)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(copy, "bin", "ninja.exe"), data, 0o755); err != nil {
		return "", err
	}
	return copy, nil
}

// setLocalProperty sets one key of a Gradle local.properties, keeping the rest.
func setLocalProperty(path, key, value string) error {
	data, _ := os.ReadFile(path)
	line := key + "=" + value
	var lines []string
	replaced := false
	for _, kept := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(kept), key+"=") {
			kept, replaced = line, true
		}
		if kept != "" {
			lines = append(lines, kept)
		}
	}
	if !replaced {
		lines = append(lines, line)
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// propertyPath writes a Windows path for a .properties file: forward slashes, the drive's colon escaped.
func propertyPath(path string) string {
	return strings.Replace(filepath.ToSlash(path), ":", `\:`, 1)
}
