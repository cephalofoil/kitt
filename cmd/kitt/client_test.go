package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeClient stands in for adb and the fingerprint: the install stamp the
// device reports and the lane's fingerprint.
func fakeClient(t *testing.T, stamp, print string, printErr error) {
	t.Helper()
	t.Setenv("KITT_HOME", t.TempDir())
	oldStamp, oldPrint := clientStamp, laneFingerprint
	t.Cleanup(func() { clientStamp, laneFingerprint = oldStamp, oldPrint })
	clientStamp = func(device, string) (string, error) { return stamp, nil }
	laneFingerprint = func(Lane, RepoConfig, App, string) (string, error) { return print, printErr }
}

func TestClientStatus(t *testing.T) {
	lane := Lane{Name: "eng-1", Path: "/repo/r-lanes/eng-1"}
	app := App{Name: "mobile", Kind: "expo", Package: "com.app.dev"}
	built := ClientBuild{Platform: "android", Package: "com.app.dev", Fingerprint: "aaaa1111", Lane: "main", Commit: "c0ffee1234", At: time.Now()}
	for _, c := range []struct {
		what     string
		stamp    string
		print    string
		printErr error
		record   bool
		want     string
		fix      bool
	}{
		{what: "not installed", stamp: "", want: "missing", fix: true},
		{what: "installed by hand", stamp: "/data/app/x/base.apk", print: "aaaa1111", want: "unknown", fix: true},
		{what: "built by kitt, same native code", stamp: "/data/app/x/base.apk", print: "aaaa1111", record: true, want: "current"},
		{what: "built by kitt, the lane changed native code", stamp: "/data/app/x/base.apk", print: "bbbb2222", record: true, want: "stale", fix: true},
		{what: "no fingerprint to compare", stamp: "/data/app/x/base.apk", printErr: fail("no @expo/fingerprint"), record: true, want: "unknown"},
	} {
		t.Run(c.what, func(t *testing.T) {
			fakeClient(t, c.stamp, c.print, c.printErr)
			if c.record {
				recordClient(c.stamp, built)
			}
			st := clientStatus(lane, RepoConfig{}, app, pixel)
			if st.State != c.want {
				t.Fatalf("state %q, want %q (%s)", st.State, c.want, st.line())
			}
			if got := st.fix(lane) != ""; got != c.fix {
				t.Fatalf("fix %q, want one: %v", st.fix(lane), c.fix)
			}
		})
	}
}

func TestCheckClient(t *testing.T) {
	lane := Lane{Name: "eng-1"}
	app := App{Name: "mobile", Kind: "expo", Package: "com.app.dev"}
	stamp := "/data/app/x/base.apk"

	fakeClient(t, "", "", nil)
	if _, err := checkClient(lane, RepoConfig{}, app, pixel); err == nil || !strings.Contains(err.Error(), "kitt client build eng-1") {
		t.Fatalf("a missing client: %v, want an error naming kitt client build", err)
	}

	fakeClient(t, stamp, "bbbb2222", nil)
	recordClient(stamp, ClientBuild{Fingerprint: "aaaa1111", At: time.Now()})
	if note, err := checkClient(lane, RepoConfig{}, app, pixel); err != nil || !strings.Contains(note, "warning") || !strings.Contains(note, "stale") {
		t.Fatalf("a stale client: %q, %v; want a warning", note, err)
	}

	fakeClient(t, stamp, "aaaa1111", nil)
	recordClient(stamp, ClientBuild{Fingerprint: "aaaa1111", At: time.Now()})
	if note, err := checkClient(lane, RepoConfig{}, app, pixel); err != nil || note != "" {
		t.Fatalf("a current client: %q, %v; want nothing", note, err)
	}
}

func TestParseFingerprint(t *testing.T) {
	for _, c := range []struct{ out, want string }{
		{`{"sources":[{"hash":"0011"}],"hash":"89a06f63bdeee5e25b6c99bdf06f1d61707524af"}`, "89a06f63bdeee5e25b6c99bdf06f1d61707524af"},
		{"Loading config\n89a06f63bdeee5e25b6c99bdf06f1d61707524af\n", "89a06f63bdeee5e25b6c99bdf06f1d61707524af"},
	} {
		got, err := parseFingerprint(c.out)
		if err != nil || got != c.want {
			t.Fatalf("parseFingerprint(%q) = %q, %v; want %q", c.out, got, err, c.want)
		}
	}
	if _, err := parseFingerprint("Error: Cannot find module"); err == nil {
		t.Fatal("no hash in the output: want an error")
	}
}

func TestRecordClientKeepsTheNewest(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	start := time.Now()
	for i := 0; i < maxClientBuilds+5; i++ {
		recordClient(strings.Repeat("s", i+1), ClientBuild{At: start.Add(time.Duration(i) * time.Minute)})
	}
	clients := loadClientRecords().Installs
	if len(clients) != maxClientBuilds {
		t.Fatalf("%d kept, want %d", len(clients), maxClientBuilds)
	}
	if _, ok := clients["s"]; ok {
		t.Fatal("the oldest was kept")
	}
}

func TestClientRoot(t *testing.T) {
	t.Setenv("KITT_CLIENT_DIR", "/short")
	if got := clientRoot("/src/app"); got != "/short" {
		t.Fatalf("KITT_CLIENT_DIR: %q", got)
	}
}

func TestNinjaVersion(t *testing.T) {
	for out, want := range map[string]int{"1.10.2\n": 110, "1.12.1": 112, "1.13.0.git": 113, "": 0} {
		if got := parseNinjaVersion(out); got != want {
			t.Fatalf("parseNinjaVersion(%q) = %d, want %d", out, got, want)
		}
	}
}

func TestSDKCMakePrefersTheGradleDefault(t *testing.T) {
	sdk := t.TempDir()
	for _, v := range []string{"3.18.1", "3.22.1", "3.31.6"} {
		if err := os.MkdirAll(filepath.Join(sdk, "cmake", v), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := sdkCMake(sdk)
	if err != nil || filepath.Base(got) != "3.22.1" {
		t.Fatalf("got %q, %v; want 3.22.1", got, err)
	}
	if _, err := sdkCMake(t.TempDir()); err == nil {
		t.Fatal("an SDK without CMake: want an error")
	}
}

func TestSetLocalProperty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local.properties")
	if err := os.WriteFile(path, []byte("sdk.dir=C\\:/sdk\r\ncmake.dir=old\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := setLocalProperty(path, "cmake.dir", propertyPath(`C:\kitt\cmake\3.22.1`)); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if want := "sdk.dir=C\\:/sdk\ncmake.dir=C\\:/kitt/cmake/3.22.1\n"; string(data) != want && filepath.Separator == '\\' {
		t.Fatalf("got %q, want %q", data, want)
	}
	if !strings.Contains(string(data), "sdk.dir=") || strings.Contains(string(data), "cmake.dir=old") {
		t.Fatalf("got %q: the other keys stay, the old value goes", data)
	}
}

func TestSimAppMissing(t *testing.T) {
	for out, want := range map[string]bool{
		"xcrun simctl: An error was encountered processing the command (domain=NSPOSIXErrorDomain, code=2): No such file or directory":               true,
		"xcrun simctl: An error was encountered processing the command (domain=com.apple.CoreSimulator.SimError, code=405): current state: Shutdown": false,
		"xcrun simctl: Invalid device: 0000": false,
	} {
		if got := simAppMissing(fail("%s", out)); got != want {
			t.Fatalf("simAppMissing(%q) = %v, want %v", out, got, want)
		}
	}
}

func TestBuildReleasesOnlyTheLockItTook(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	lane := Lane{Repo: "r", Name: "eng-1", Path: "/repo/r-lanes/eng-1"}

	release, err := takeEmulatorForBuild(lane)
	if err != nil {
		t.Fatal(err)
	}
	if currentEmulatorLock() == nil {
		t.Fatal("the build did not take the emulator")
	}
	release()
	if held := currentEmulatorLock(); held != nil {
		t.Fatalf("still held by %s after the build", held.Name)
	}

	if _, err := takeEmulator(lane, "", false); err != nil {
		t.Fatal(err)
	}
	if release, err = takeEmulatorForBuild(lane); err != nil {
		t.Fatal(err)
	}
	release()
	if currentEmulatorLock() == nil {
		t.Fatal("the build released a lock the lane held before it")
	}

	other := Lane{Repo: "r", Name: "eng-2", Path: "/repo/r-lanes/eng-2"}
	if _, err := takeEmulatorForBuild(other); err == nil {
		t.Fatal("a build took the emulator another lane holds")
	}
}

func TestAppIDOnIOS(t *testing.T) {
	const manifest = `{"expo":{"slug":"app","android":{"package":"com.app"},"ios":{"bundleIdentifier":"com.app.ios"}}}`
	for _, c := range []struct {
		what string
		app  App
		want string
	}{
		{"kitt.toml names the dev variant", App{Package: "com.app.dev"}, "com.app.dev"},
		{"kitt.toml names the bundle id", App{Package: "com.app.dev", BundleID: "com.app.ios.dev"}, "com.app.ios.dev"},
		{"kitt.toml names app.json's own package", App{Package: "com.app"}, "com.app.ios"},
		{"kitt.toml names nothing", App{}, "com.app.ios"},
	} {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "app.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		fillExpo(root, &c.app)
		if got := c.app.appID("ios"); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

// The fingerprint line reads an ignored file, so a kept fingerprint shows as the old hash.
func TestLaneFingerprintFollowsTheInstalledPackages(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "node_modules/\nnative.txt\n")
	write("bun.lock", "expo 2\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "first"}} {
		if _, err := run(root, "git", args...); err != nil {
			t.Fatal(err)
		}
	}
	lane := Lane{Repo: "r", Name: "eng-1", Path: root, Main: root, Managed: true}
	app := App{Name: "mobile", Kind: "expo", Dir: ".", Fingerprint: "git hash-object native.txt"}
	print := func() string {
		t.Helper()
		hash, err := laneFingerprint(lane, RepoConfig{}, app, "android")
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}

	write("node_modules/@expo/ui/package.json", `{"version":"58.2.0"}`)
	write("native.txt", "old")
	old := print()
	write("native.txt", "new")
	if got := print(); got != old {
		t.Fatalf("taken again (%s) though nothing it depends on changed", got)
	}
	write("node_modules/@expo/ui/package.json", `{"version":"58.2.1"}`)
	if got := print(); got == old {
		t.Fatal("still the old fingerprint after the packages were installed anew")
	}
}
