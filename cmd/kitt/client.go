package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// The dev client is the one native build on the device every lane's bundle
// runs in. Lanes never build it: a lane only serves JavaScript. When a lane's
// native code (its native modules, the SDK, the app config) differs from the
// client's, the app crashes or misbehaves in ways a proof must not record.
//
// kitt knows which native code a client holds by its fingerprint (Expo's
// @expo/fingerprint: a hash of everything native). `kitt client build` builds
// the lane's own in a checkout of kitt's at a short path (Windows: CMake's
// ninja fails on the long paths under a lanes folder), installs it, and keeps
// the fingerprint under the install's own stamp, which changes with every install.

// ClientBuild is one install kitt made: what native code it holds and where it came from.
type ClientBuild struct {
	Platform    string    `json:"platform"`
	Package     string    `json:"package"`
	Device      string    `json:"device"`
	Fingerprint string    `json:"fingerprint"`
	Lane        string    `json:"lane"`
	Commit      string    `json:"commit"`
	At          time.Time `json:"at"`
}

// ClientPrint is a lane's fingerprint for one platform, and the checkout content it was taken of.
type ClientPrint struct {
	Tree string `json:"tree"`
	Hash string `json:"hash"`
}

// ClientStatus says whether the dev client on a device can run a lane's bundle.
// State is current, stale, missing or unknown.
type ClientStatus struct {
	V        int          `json:"v"`
	Lane     string       `json:"lane"`
	Device   string       `json:"device"`
	Platform string       `json:"platform"`
	Package  string       `json:"package"`
	State    string       `json:"state"`
	Want     string       `json:"want,omitempty"`
	Have     string       `json:"have,omitempty"`
	Built    *ClientBuild `json:"built,omitempty"`
	// Why is what kept kitt from knowing, when State is unknown.
	Why string `json:"why,omitempty"`
}

const maxClientBuilds = 30

// ClientRecords is kitt's own file of dev clients: the installs it made, by
// their stamp, and each lane's last fingerprint, by lane and platform. A file
// of its own, not state.json: a kitt of an older version, still running as a
// dashboard or a relay, rewrites state.json with only the fields it knows.
type ClientRecords struct {
	Installs map[string]ClientBuild `json:"installs,omitempty"`
	Prints   map[string]ClientPrint `json:"prints,omitempty"`
}

func clientRecordsPath() string { return filepath.Join(configDir(), "clients.json") }

func loadClientRecords() ClientRecords {
	var r ClientRecords
	_ = readJSON(clientRecordsPath(), &r)
	return r
}

// updateClientRecords changes the file under its lock, so two kitts cannot lose each other's write.
func updateClientRecords(change func(*ClientRecords)) error {
	return locked("clients", func() error {
		r := loadClientRecords()
		change(&r)
		return writeJSON(clientRecordsPath(), r)
	})
}

func printKey(lane Lane, platform string) string { return lane.key() + " " + platform }

// appID is the app's id on a platform: the iOS bundle id, else the Android package.
func (a App) appID(platform string) string {
	if platform == "ios" && a.BundleID != "" {
		return a.BundleID
	}
	return a.Package
}

// clientStamp names one install of an app on a device: its install path, which
// a new install changes (Android's /data/app/~~<random>/, a simulator's
// container UUID). "" when the app is not installed. A variable for the tests.
var clientStamp = func(d device, id string) (string, error) {
	if id == "" {
		return "", fail("no app id: set `package` (and `bundle_id` for iOS) on the app in kitt.toml")
	}
	if d.Platform == "ios" {
		out, err := runTimeout("", 20*time.Second, "xcrun", "simctl", "get_app_container", d.ID, id)
		if err != nil {
			if simAppMissing(err) {
				return "", nil
			}
			return "", err
		}
		return strings.TrimSpace(out), nil
	}
	out, err := runTimeout("", 20*time.Second, "adb", "-s", d.ID, "shell", "pm", "path", id)
	if err != nil && !strings.Contains(out, "package:") {
		// pm path exits 1 for a package that is not there.
		if strings.TrimSpace(out) == "" {
			return "", nil
		}
		return "", err
	}
	var paths []string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if path, ok := strings.CutPrefix(strings.TrimSpace(line), "package:"); ok {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return strings.Join(paths, " "), nil
}

// simAppMissing says whether simctl get_app_container failed because the app is
// not installed (POSIX error 2), not because of the simulator (shut down,
// unknown) or simctl itself.
func simAppMissing(err error) bool {
	return strings.Contains(err.Error(), "No such file or directory")
}

// fingerprintCmd is the line that prints an app's fingerprint in dir: the
// app's own `fingerprint`, else @expo/fingerprint's CLI where it is installed.
func fingerprintCmd(app App, root, dir string) (string, error) {
	if app.Fingerprint != "" {
		return app.Fingerprint, nil
	}
	if app.Kind != "expo" {
		return "", fail("%s has no fingerprint line: set `fingerprint` on the app in kitt.toml", app.Name)
	}
	cli := filepath.Join("node_modules", "@expo", "fingerprint", "bin", "cli.js")
	for at := dir; ; at = filepath.Dir(at) {
		if exists(filepath.Join(at, cli)) {
			path, err := filepath.Rel(dir, filepath.Join(at, cli))
			if err != nil {
				path = filepath.Join(at, cli)
			}
			return "node " + filepath.ToSlash(path) + " fingerprint:generate --platform {platform}", nil
		}
		if norm(at) == norm(root) || filepath.Dir(at) == at {
			break
		}
	}
	return "", fail("@expo/fingerprint is not installed in %s: kitt setup, or set `fingerprint` on the app in kitt.toml", app.Name)
}

var hexHash = regexp.MustCompile(`^[0-9a-f]{16,}$`)

// parseFingerprint reads what a fingerprint line printed: @expo/fingerprint's
// JSON (its "hash"), or a bare hash on the last line.
func parseFingerprint(out string) (string, error) {
	out = strings.TrimSpace(out)
	if start := strings.Index(out, "{"); start >= 0 {
		var print struct {
			Hash string `json:"hash"`
		}
		if json.Unmarshal([]byte(out[start:]), &print) == nil && print.Hash != "" {
			return print.Hash, nil
		}
	}
	lines := strings.Split(out, "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); hexHash.MatchString(last) {
		return last, nil
	}
	return "", fail("the fingerprint line printed no hash: %s", firstLine(out))
}

// fingerprintIn runs the fingerprint line in a checkout's app dir, with the
// environment its dev server gets: an app config reading it hashes the same.
func fingerprintIn(cfg RepoConfig, app App, lane Lane, platform string) (string, error) {
	dir := filepath.Join(lane.Path, filepath.FromSlash(app.Dir))
	line, err := fingerprintCmd(app, lane.Path, dir)
	if err != nil {
		return "", err
	}
	warnSemicolon(line)
	line = strings.ReplaceAll(cfg.expand(line, app, lane), "{platform}", platform)
	cmd := shell(dir, line)
	cmd.Env = os.Environ()
	for key, value := range appEnv(cfg, app, lane, dir) {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return "", fail("fingerprint of %s: %s", app.Name, lastLines(errb.String()+" "+err.Error(), 2))
		}
	case <-time.After(2 * time.Minute):
		_ = cmd.Process.Kill()
		return "", fail("fingerprint of %s took longer than 2 minutes", app.Name)
	}
	return parseFingerprint(out.String())
}

// laneFingerprint is the lane's fingerprint, taken again only when the
// checkout's content or its installed packages changed since. A variable for the tests.
var laneFingerprint = func(lane Lane, cfg RepoConfig, app App, platform string) (string, error) {
	// The lockfile is not what is installed: node_modules may be older until `kitt setup`.
	content := treeOf(lane.Path)
	tree := content + " " + lockHash(lane, app) + " " + installedHash(lane, app)
	if kept, ok := loadClientRecords().Prints[printKey(lane, platform)]; ok && kept.Tree == tree && content != "" {
		return kept.Hash, nil
	}
	hash, err := fingerprintIn(cfg, app, lane, platform)
	if err != nil {
		return "", err
	}
	_ = updateClientRecords(func(r *ClientRecords) {
		if r.Prints == nil {
			r.Prints = map[string]ClientPrint{}
		}
		r.Prints[printKey(lane, platform)] = ClientPrint{Tree: tree, Hash: hash}
	})
	return hash, nil
}

// installedHash is a hash of the packages installed for an app, by their
// package.json: in its own node_modules and in the checkout root's.
func installedHash(lane Lane, app App) string {
	h := sha256.New()
	dirs := []string{filepath.Join(lane.Path, filepath.FromSlash(app.Dir))}
	if norm(dirs[0]) != norm(lane.Path) {
		dirs = append(dirs, lane.Path)
	}
	for _, dir := range dirs {
		for _, pattern := range []string{"*", "@*/*"} {
			found, _ := filepath.Glob(filepath.Join(dir, "node_modules", filepath.FromSlash(pattern), "package.json"))
			for _, path := range found {
				if data, err := os.ReadFile(path); err == nil {
					fmt.Fprintf(h, "%s %d ", path, len(data))
					h.Write(data)
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// clientStatus looks at the dev client on a device against a lane's native code.
func clientStatus(lane Lane, cfg RepoConfig, app App, dev device) ClientStatus {
	id := app.appID(dev.Platform)
	st := ClientStatus{V: 1, Lane: lane.Name, Device: dev.String(), Platform: dev.Platform, Package: id}
	stamp, err := clientStamp(dev, id)
	if err != nil {
		st.State, st.Why = "unknown", err.Error()
		return st
	}
	if stamp == "" {
		st.State = "missing"
		return st
	}
	if built, ok := loadClientRecords().Installs[stamp]; ok {
		st.Built = &built
		st.Have = built.Fingerprint
	}
	want, err := laneFingerprint(lane, cfg, app, dev.Platform)
	st.Want = want
	switch {
	case err != nil:
		st.State, st.Why = "unknown", err.Error()
	case st.Built == nil:
		st.State, st.Why = "unknown", "this install was not built by kitt"
	case st.Have == want:
		st.State = "current"
	default:
		st.State = "stale"
	}
	return st
}

// line is the status as one line: what the dev client holds against the lane.
func (st ClientStatus) line() string {
	switch st.State {
	case "current":
		return fmt.Sprintf("%s on %s holds the lane's native code (%s)", st.Package, st.Device, short(st.Want))
	case "stale":
		from := ""
		if st.Built != nil {
			from = fmt.Sprintf(", built from %s %s %s ago", st.Built.Lane, short(st.Built.Commit), ago(st.Built.At))
		}
		return fmt.Sprintf("%s on %s is stale: it holds native code %s%s, the lane needs %s", st.Package, st.Device, short(st.Have), from, short(st.Want))
	case "missing":
		return fmt.Sprintf("%s is not installed on %s", st.Package, st.Device)
	}
	return fmt.Sprintf("%s on %s: native code unknown (%s)", st.Package, st.Device, st.Why)
}

// fix is what makes the client right, or "".
func (st ClientStatus) fix(lane Lane) string {
	switch st.State {
	case "stale", "missing":
		return "kitt client build " + lane.Name
	case "unknown":
		if st.Built == nil && st.Want != "" {
			return "kitt client build " + lane.Name + " installs one kitt knows"
		}
	}
	return ""
}

// checkClient is the dev client check before a lane's bundle is loaded: a
// missing client fails; a stale one is a warning, in a proof too (the
// fingerprint also changes for things the device's platform never sees), and
// an unknown one a note.
func checkClient(lane Lane, cfg RepoConfig, app App, dev device) (string, error) {
	st := clientStatus(lane, cfg, app, dev)
	switch st.State {
	case "current":
		return "", nil
	case "missing":
		return "", fail("the dev client %s: %s", st.line(), st.fix(lane))
	case "stale":
		return "warning: the dev client may lack the lane's native code: " + st.line() + ". " + st.fix(lane), nil
	}
	if st.Built == nil && st.Want != "" {
		return "dev client not built by kitt, its native code is unknown: " + st.fix(lane), nil
	}
	return "", nil
}

// --- kitt client ------------------------------------------------------------------

func cmdClient(args []string) error {
	rest, opts := flags(args, "json", "force")
	sub := ""
	if len(rest) > 0 && (rest[0] == "build" || rest[0] == "status") {
		sub, rest = rest[0], rest[1:]
	}
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	app := cfg.expo()
	if app == nil {
		return fail("%s has no expo app: there is no dev client", lane.Repo)
	}
	dev, err := pickDevice(cfg)
	if err != nil {
		return err
	}
	if sub == "build" {
		return clientBuild(lane, cfg, *app, dev, opts["force"] != "")
	}
	st := clientStatus(lane, cfg, *app, dev)
	if opts["json"] != "" {
		data, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(data))
		return nil
	}
	fmt.Printf("client    %s\n", st.line())
	if fix := st.fix(lane); fix != "" {
		fmt.Printf("          %s\n", fix)
	}
	return nil
}

// clientRoot is where kitt keeps its build checkouts and built apps: short on
// Windows, where CMake's ninja cannot reach past 260 characters and the
// native build repeats the source path inside its object paths.
func clientRoot(main string) string {
	if dir := os.Getenv("KITT_CLIENT_DIR"); dir != "" {
		return dir
	}
	if runtime.GOOS == "windows" {
		if volume := filepath.VolumeName(main); volume != "" {
			return volume + `\kitt`
		}
	}
	return filepath.Join(configDir(), "client")
}

// clientCheckout is the build checkout's own record: what it was installed and built at.
type clientCheckout struct {
	Lock        string `json:"lock"`
	Fingerprint string `json:"fingerprint"`
}

// clientBuildCmd is the line that builds the dev client and installs it on the device.
func clientBuildCmd(app App, root, dir string) (string, error) {
	if app.ClientBuild != "" {
		return app.ClientBuild, nil
	}
	if app.Kind != "expo" {
		return "", fail("%s has no client_build line: set it on the app in kitt.toml", app.Name)
	}
	_, runner := packageManager(root, dir)
	return runner + " expo run:{platform} --no-bundler --device {device}", nil
}

// takeEmulatorForBuild takes the emulator for a build and returns what gives it
// back: a lock the lane already held, or a proof it is running, keeps it.
func takeEmulatorForBuild(lane Lane) (func(), error) {
	before := currentEmulatorLock()
	held, err := takeEmulator(lane, "", false)
	if err != nil {
		return nil, err
	}
	if held != nil {
		return nil, fail("the emulator is held by %s (since %s): build when it is free", held.Name, ago(held.At))
	}
	if before != nil && before.Lane == lane.key() {
		return func() {}, nil
	}
	return func() {
		if entry := loadState().Lanes[lane.key()]; entry == nil || entry.Proof == nil || entry.Proof.Status != "running" {
			releaseEmulator(lane)
		}
	}, nil
}

// clientBuild builds the lane's dev client in kitt's build checkout and installs it.
func clientBuild(lane Lane, cfg RepoConfig, app App, dev device, force bool) error {
	// Installing replaces the app on the one device: not under another lane's proof.
	release, err := takeEmulatorForBuild(lane)
	if err != nil {
		return err
	}
	defer release()

	want, err := laneFingerprint(lane, cfg, app, dev.Platform)
	if err != nil {
		return err
	}
	if !force {
		if st := clientStatus(lane, cfg, app, dev); st.State == "current" {
			fmt.Println("client    " + st.line() + ": nothing to build (--force builds anyway)")
			return nil
		}
		if ok, err := installCached(cfg, app, dev, want, lane); err != nil {
			return err
		} else if ok {
			return nil
		}
	}

	root := filepath.Join(clientRoot(lane.Main), lane.Repo)
	build := Lane{Repo: lane.Repo, Main: lane.Main, Path: root, Name: lane.Name, Slot: lane.Slot, Managed: true}
	fmt.Printf("client    building %s's native code (%s) for %s in %s\n", lane.Name, short(want), dev, root)
	commit, err := checkoutLane(lane, root)
	if err != nil {
		return err
	}
	linkFiles(build, cfg, os.Stdout)

	dir := filepath.Join(root, filepath.FromSlash(app.Dir))
	var record clientCheckout
	_ = readJSON(filepath.Join(root, ".kitt-client.json"), &record)
	if lock := lockHash(build, app); lock != record.Lock || !exists(filepath.Join(dir, "node_modules")) {
		release := acquireSetup(build)
		for _, line := range append(append([]string{}, cfg.Setup...), app.Setup...) {
			at := dir
			if contains(cfg.Setup, line) {
				at = root
			}
			if !runSetup(at, cfg.expand(line, app, build), line, cfg.scrub) {
				release()
				return fail("the build checkout's setup failed: %s", line)
			}
		}
		release()
		record.Lock = lock
		record.Fingerprint = ""
	}

	got, err := fingerprintIn(cfg, app, build, dev.Platform)
	if err != nil {
		return err
	}
	if got != want {
		fmt.Printf("client    note: the build checkout's fingerprint is %s, the lane's %s: kitt records the one it built. Are the lane's packages older than its lockfile? kitt setup %s\n", short(got), short(want), lane.Name)
	}
	// Native folders generated from the config (CNG) are made again when the
	// native code changed; kept, they spare an unchanged build its compile.
	if record.Fingerprint != got {
		for _, native := range []string{"android", "ios"} {
			path := filepath.Join(dir, native)
			if exists(path) && ignored(root, path) {
				_ = deleteTree(path)
			}
		}
	}

	// Windows: React Native's C++ needs a ninja that builds past MAX_PATH. Checked
	// before anything is built, so a machine without one hears it at once.
	if runtime.GOOS == "windows" && dev.Platform == "android" && app.Kind == "expo" && app.ClientBuild == "" {
		cmake, err := longPathCMake(clientRoot(lane.Main))
		if err != nil {
			return err
		}
		if !exists(filepath.Join(dir, "android")) {
			_, runner := packageManager(root, dir)
			if err := runClientLine(cfg, app, build, dir, runner+" expo prebuild --platform android --no-install"); err != nil {
				return err
			}
		}
		if err := setLocalProperty(filepath.Join(dir, "android", "local.properties"), "cmake.dir", propertyPath(cmake)); err != nil {
			return err
		}
		fmt.Printf("client    CMake from %s (its ninja builds past 260 characters)\n", cmake)
	}

	line, err := clientBuildCmd(app, root, dir)
	if err != nil {
		return err
	}
	warnSemicolon(line)
	line = strings.NewReplacer("{platform}", dev.Platform, "{device}", dev.ID).Replace(cfg.expand(line, app, build))
	if err := runClientLine(cfg, app, build, dir, line); err != nil {
		return err
	}
	record.Fingerprint = got
	_ = writeJSON(filepath.Join(root, ".kitt-client.json"), record)

	stamp, err := clientStamp(dev, app.appID(dev.Platform))
	if err != nil {
		return err
	}
	if stamp == "" {
		return fail("the build ran, but %s is not installed on %s: is client_build installing it there?", app.appID(dev.Platform), dev)
	}
	recordClient(stamp, ClientBuild{Platform: dev.Platform, Package: app.appID(dev.Platform), Device: dev.String(), Fingerprint: got, Lane: lane.Name, Commit: commit, At: time.Now()})
	// Only a build of the lane's own fingerprint is kept: the next build looks for that one.
	if got == want {
		keepApk(lane, app, dev, dir, got)
	}
	fmt.Printf("client    %s now holds %s's native code (%s): kitt emu %s loads its bundle\n", dev, lane.Name, short(got), lane.Name)
	return nil
}

// checkoutLane puts the lane's content, committed or not, into the build
// checkout: a clone sharing the main checkout's objects, so it is no worktree
// of the repo and no lane, and a checkout of it costs no download.
func checkoutLane(lane Lane, root string) (string, error) {
	commit, err := run(lane.Path, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	tree := treeOf(lane.Path)
	if !exists(filepath.Join(root, ".git")) {
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			return "", err
		}
		if _, err := runTimeout("", 5*time.Minute, "git", "clone", "--quiet", "--shared", "--no-checkout", lane.Main, root); err != nil {
			return "", err
		}
	}
	if _, err := runTimeout(root, 5*time.Minute, "git", "-c", "core.longpaths=true", "checkout", "--quiet", "--force", "--detach", commit); err != nil {
		return "", err
	}
	// The lane's uncommitted changes too: treeOf wrote its content into the shared objects.
	if tree != "" {
		if _, err := runTimeout(root, 5*time.Minute, "git", "-c", "core.longpaths=true", "read-tree", "--reset", "-u", tree); err != nil {
			return "", err
		}
	}
	return commit, nil
}

// ignored says whether git ignores a path in a checkout.
func ignored(root, path string) bool {
	_, err := run(root, "git", "check-ignore", "-q", path)
	return err == nil
}

// recordClient keeps what an install holds, the newest few.
func recordClient(stamp string, build ClientBuild) {
	_ = updateClientRecords(func(r *ClientRecords) {
		if r.Installs == nil {
			r.Installs = map[string]ClientBuild{}
		}
		r.Installs[stamp] = build
		for len(r.Installs) > maxClientBuilds {
			oldest := ""
			for key, kept := range r.Installs {
				if oldest == "" || kept.At.Before(r.Installs[oldest].At) {
					oldest = key
				}
			}
			delete(r.Installs, oldest)
		}
	})
}

// --- Built apps, kept by fingerprint ----------------------------------------------

// An Android build is kept as its APK, by fingerprint and the device's ABI: a
// device that lost the app (a wiped or new emulator) gets it back in seconds.

func apkPath(repo string, app App, print, abi string) string {
	key := sha256.Sum256([]byte(app.Package + " " + print + " " + abi))
	return filepath.Join(configDir(), "client", repo, hex.EncodeToString(key[:])[:20]+".apk")
}

func deviceABI(dev device) string {
	out, err := run("", "adb", "-s", dev.ID, "shell", "getprop", "ro.product.cpu.abi")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// keepApk copies the debug APK the build made, when there is one.
func keepApk(lane Lane, app App, dev device, dir, print string) {
	if dev.Platform != "android" {
		return
	}
	abi := deviceABI(dev)
	built := filepath.Join(dir, "android", "app", "build", "outputs", "apk", "debug", "app-debug.apk")
	data, err := os.ReadFile(built)
	if err != nil || abi == "" {
		return
	}
	path := apkPath(lane.Repo, app, print, abi)
	if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
		_ = os.WriteFile(path, data, 0o644)
	}
}

// installCached installs a kept APK of the lane's fingerprint, when there is one.
func installCached(cfg RepoConfig, app App, dev device, print string, lane Lane) (bool, error) {
	if dev.Platform != "android" {
		return false, nil
	}
	abi := deviceABI(dev)
	if abi == "" {
		return false, nil
	}
	path := apkPath(lane.Repo, app, print, abi)
	if !exists(path) {
		return false, nil
	}
	fmt.Printf("client    installing the kept build of %s (%s) on %s\n", short(print), abi, dev)
	if _, err := runTimeout("", 5*time.Minute, "adb", "-s", dev.ID, "install", "-r", "-d", path); err != nil {
		fmt.Printf("client    the kept build did not install (%s): building\n", firstLine(err.Error()))
		return false, nil
	}
	stamp, err := clientStamp(dev, app.Package)
	if err != nil || stamp == "" {
		return false, err
	}
	commit, _ := run(lane.Path, "git", "rev-parse", "HEAD")
	recordClient(stamp, ClientBuild{Platform: dev.Platform, Package: app.Package, Device: dev.String(), Fingerprint: print, Lane: lane.Name, Commit: commit, At: time.Now()})
	fmt.Printf("client    %s now holds %s's native code (%s): kitt emu %s loads its bundle\n", dev, lane.Name, short(print), lane.Name)
	return true, nil
}

// runClientLine runs one line of the build in the build checkout, with the
// app's environment, its output shown as it comes.
func runClientLine(cfg RepoConfig, app App, build Lane, dir, line string) error {
	fmt.Printf("client    %s  (%s)\n", line, filepath.ToSlash(dir))
	cmd := shell(dir, line)
	cmd.Env = os.Environ()
	for key, value := range appEnv(cfg, app, build, dir) {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var tail bytes.Buffer
	out := &scrubWriter{w: os.Stdout, scrub: cfg.scrub}
	cmd.Stdout = io.MultiWriter(out, &tail)
	cmd.Stderr = cmd.Stdout
	err := cmd.Run()
	out.flush()
	if err != nil {
		return fail("the dev client build failed at `%s`: %s", line, lastLines(errorLines(tail.String()), errorTail))
	}
	return nil
}

// errorLines are the lines of a build's output that say what went wrong, when
// it names them (Gradle's "What went wrong", a compiler's "error:"); else all of it.
func errorLines(out string) string {
	var kept []string
	for _, line := range strings.Split(out, "\n") {
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error:") || strings.Contains(line, "What went wrong") || strings.Contains(line, "FAILED") {
			kept = append(kept, line)
		}
	}
	if len(kept) == 0 {
		return out
	}
	return strings.Join(kept, "\n")
}
