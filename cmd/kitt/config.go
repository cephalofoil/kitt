package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Global is kitt's own config: the repos it knows.
type Global struct {
	// Herdr is the herdr kitt uses: app, tui, or "" for auto (`kitt herdr use`).
	Herdr string    `toml:"herdr,omitempty"`
	Repos []RepoRef `toml:"repo"`
}

type RepoRef struct {
	Name string `toml:"name"`
	Path string `toml:"path"`
}

// RepoConfig is a repo's kitt.toml. Everything project-specific lives there, in
// the repo; what it leaves out is detected from the checkout.
type RepoConfig struct {
	Name         string   `toml:"name"`
	Base         string   `toml:"base"`
	Lanes        string   `toml:"lanes"`
	BranchPrefix string   `toml:"branch_prefix"`
	Link         []string `toml:"link"`
	Setup        []string `toml:"setup"`
	// Checks are the repo's own checks, run from the lane's root by `kitt check`
	// after the apps' (a linter over the diff). {base} is the diff base, origin/<base>.
	Checks []string `toml:"checks"`
	// Acceptance are the files and folders, from the repo's root, that say when work
	// is accepted: `kitt check --strict` refuses a lane that changed one since its base.
	Acceptance []string `toml:"acceptance"`
	Agent      AgentCfg `toml:"agent"`
	Emulator   EmuCfg   `toml:"emulator"`
	Proof      ProofCfg `toml:"proof"`
	Stack      StackCfg `toml:"stack"`
	// DB is the database the apps talk to; nil when kitt.toml has no [db].
	DB     *DBCfg    `toml:"db"`
	Doctor DoctorCfg `toml:"doctor"`
	// Tracker is where the repo's issues live; github unless [tracker] says linear.
	Tracker TrackerCfg `toml:"tracker"`
	// Test and Ship are the lines `kitt test` runs and the pull request `kitt ship` opens.
	Test TestCfg `toml:"test"`
	Ship ShipCfg `toml:"ship"`
	// Cloud is how the project runs in a Claude cloud session (kitt:factory).
	Cloud CloudCfg `toml:"cloud"`
	// Journeys are the proofs `kitt prove` runs.
	Journeys []Journey `toml:"journey"`
	Apps     []App     `toml:"app"`
	// Device is the phone on the Wi-Fi as one device: [device] port is the one
	// address the dev client keeps, whichever lane the phone is sent.
	Device DeviceCfg `toml:"device"`

	// Source says where the config came from: a kitt.toml path, or "detected".
	Source string `toml:"-"`
	// Notes are what an agent's draft was unsure about; they are written into the file as comments.
	Notes []string `toml:"-"`
	// DBErr is what is wrong with [db]; commands that need the database say it.
	DBErr error `toml:"-"`
	// TrackerErr is what is wrong with [tracker]; commands that need the tracker say it.
	TrackerErr error `toml:"-"`
	// TestErr and ShipErr are what is wrong with [test] and [ship].
	TestErr, ShipErr error `toml:"-"`
	// CloudErr is what is wrong with [cloud].
	CloudErr error `toml:"-"`
	// JourneyErr is what is wrong with [[journey]].
	JourneyErr error `toml:"-"`
	// ProofErr is what is wrong with [proof] mode, SheetErr with [proof.sheet].
	ProofErr error `toml:"-"`
	SheetErr error `toml:"-"`
	// RulesErr is why the file [agent] rules names cannot be read.
	RulesErr error `toml:"-"`
	// shotsDir is what {shots} stands for while a journey runs.
	shotsDir string
	// dbVals are the database's own values, filled by withDB for {db:KEY}.
	dbVals map[string]string
}

type AgentCfg struct {
	Kind   string `toml:"kind"`
	Prompt string `toml:"prompt"`
	// Rules is a file in the repo that says how work is done here: it adds to the prompt, never replaces it.
	Rules string `toml:"rules"`
}

type EmuCfg struct {
	// Platform is android, ios or auto (the default): which device kitt drives.
	Platform  string `toml:"platform"`
	Serial    string `toml:"serial"`
	Simulator string `toml:"simulator"`
	Reverse   []int  `toml:"reverse"`
}

// StackCfg says how a repo's lanes share the machine. Mode "parallel" (the
// default): every lane runs its own servers on its own ports. Mode "single":
// one lane's stack runs at a time, and taking it stops the one before.
type StackCfg struct {
	Mode string `toml:"mode"`
	// LeaseTTL is how long a held stack stays held without a word from its holder (default 20m).
	LeaseTTL string `toml:"lease_ttl"`
	// Keep names apps the single mode never stops, beside the shared ones (a database).
	Keep []string `toml:"keep"`
}

func (s StackCfg) single() bool { return s.Mode == "single" }

func (s StackCfg) ttl() time.Duration {
	if d, err := time.ParseDuration(s.LeaseTTL); err == nil && d > 0 {
		return d
	}
	return 20 * time.Minute
}

type DeviceCfg struct {
	// Port is the phone's one address on this machine (default 8080).
	Port int `toml:"port"`
}

func (d DeviceCfg) port() int {
	if d.Port > 0 {
		return d.Port
	}
	return 8080
}

type ProofCfg struct {
	// Mode is what the repo wants of pictures on a lane's test card: "off" none,
	// "suggest" (the default) the agent names one and the person decides,
	// "required" one for every change that can be seen.
	Mode   string `toml:"mode"`
	Guide  string `toml:"guide"`
	WaitMs int    `toml:"wait_ms"`
	// Prune: kitt rm and kitt rm --merged also remove the proofs of finished issues.
	// Off unless the repo turns it on: deleting files is a person's choice.
	Prune bool `toml:"prune,omitempty"`
	// Sheet is how the repo's proof sheets look; kitt's own look without it.
	Sheet SheetCfg `toml:"sheet"`
}

// App is one runnable part of a repo. Kind is expo, web or backend.
type App struct {
	Name    string `toml:"name"`
	Kind    string `toml:"kind"`
	Dir     string `toml:"dir"`
	Port    int    `toml:"port"`
	PortEnv string `toml:"port_env"`
	Shared  bool   `toml:"shared"`
	Dev     string `toml:"dev"`
	Stop    string `toml:"stop"`
	// CloudDev starts the app in a Claude cloud session instead of Dev (Expo's web
	// version in place of the dev client).
	CloudDev string            `toml:"cloud_dev"`
	EnvFiles []string          `toml:"env_files"`
	Env      map[string]string `toml:"env"`
	Setup    []string          `toml:"setup"`
	Lazy     bool              `toml:"lazy"`
	Checks   []string          `toml:"checks"`
	Scheme   string            `toml:"scheme"`
	Package  string            `toml:"package"`
	// BundleID is the iOS bundle id of an expo app's dev client, when it is not
	// Package. Empty: app.json's, unless Package differs from app.json's own.
	BundleID string `toml:"bundle_id"`
	// Fingerprint prints the hash of the app's native code ({platform} is filled):
	// what a dev client must hold to run a lane's bundle. Expo's @expo/fingerprint when empty.
	Fingerprint string `toml:"fingerprint"`
	// ClientBuild builds the dev client and installs it on the device ({platform}
	// and {device} are filled), run in kitt's build checkout. `expo run` when empty.
	ClientBuild string `toml:"client_build"`
	// Phone is how a phone on the Wi-Fi loads the app. "" (the default): a
	// Metro of its own, told this machine's address. "shared": the lane's own
	// Metro, for an app that turns localhost into its Metro's host by itself:
	// one bundle for the emulator and the phone, and the phone's address stays
	// the lane's Metro port.
	Phone string `toml:"phone"`
	// Own is "touched" for an app a lane runs only when it changes the app's
	// files: other lanes use the main checkout's, which kitt starts when one
	// needs it ({port:name} points there). "" (the default): every lane runs its own.
	Own string `toml:"own"`
	// EnvOut is a file, in the app's dir, that `up` writes the lane's [app.env]
	// and port_env values into: for setups that read env files with them
	// winning over the process environment (Expo CLI's own loader does not, by
	// its source; an app.config.js using dotenv with override does).
	EnvOut string `toml:"env_out"`
	// fromScheme and fromPackage are what fillExpo read from app.json: not the
	// repo's choice, so `kitt init` does not write them down.
	fromScheme, fromPackage string
}

func configDir() string {
	if dir := os.Getenv("KITT_HOME"); dir != "" {
		return dir
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base, _ = os.UserHomeDir()
	}
	return filepath.Join(base, "kitt")
}

func loadGlobal() Global {
	var g Global
	_, _ = toml.DecodeFile(filepath.Join(configDir(), "config.toml"), &g)
	return g
}

func saveGlobal(g Global) error {
	if err := os.MkdirAll(configDir(), 0o755); err != nil {
		return err
	}
	file, err := os.Create(filepath.Join(configDir(), "config.toml"))
	if err != nil {
		return err
	}
	defer file.Close()
	return toml.NewEncoder(file).Encode(g)
}

// loadRepoConfig reads kitt.toml from the lane, else from the main checkout,
// and fills whatever is missing from what the checkout itself shows.
func loadRepoConfig(mainRoot, laneRoot string) RepoConfig {
	var cfg RepoConfig
	cfg.Source = "detected"

	// The repo's own file wins; one kept in kitt's home stands in until the repo has it.
	var candidates []string
	// A fork's PR (and the old review lane) runs on the repo's own setup: a
	// fork's kitt.toml is not trusted to run commands.
	if entry := loadState().Lanes[norm(laneRoot)]; laneRoot != "" && entry != nil && (entry.ReviewLane || entry.MainConfig) {
		laneRoot = ""
	}
	for _, root := range []string{laneRoot, mainRoot} {
		if root != "" {
			candidates = append(candidates, filepath.Join(root, "kitt.toml"))
		}
	}
	candidates = append(candidates, filepath.Join(configDir(), "repos", filepath.Base(mainRoot)+".toml"))
	for _, path := range candidates {
		if meta, err := toml.DecodeFile(path, &cfg); err == nil {
			cfg.Source = path
			cfg.DBErr = checkDB(cfg.DB, meta)
			cfg.TrackerErr = checkTracker(&cfg.Tracker, meta)
			cfg.TestErr, cfg.ShipErr = unknownKeys(meta, "test"), unknownKeys(meta, "ship")
			cfg.CloudErr = checkCloud(cfg.Cloud, cfg.Apps, meta)
			cfg.JourneyErr = checkJourneys(cfg.Journeys, meta)
			cfg.ProofErr = checkProofMode(cfg.Proof.Mode)
			cfg.SheetErr = checkSheet(cfg.Proof.Sheet, meta)
			_, cfg.RulesErr = readRules(mainRoot, cfg.Agent.Rules)
			break
		}
	}

	if cfg.Tracker.Kind == "" {
		cfg.Tracker.Kind = "github"
	}
	if cfg.Name == "" {
		cfg.Name = filepath.Base(mainRoot)
	}
	if cfg.Base == "" {
		cfg.Base = detectBase(mainRoot)
	}
	if cfg.BranchPrefix == "" {
		cfg.BranchPrefix = "feat/"
	}
	if cfg.Lanes == "" {
		cfg.Lanes = "../" + filepath.Base(mainRoot) + "-lanes"
	}
	if cfg.Agent.Kind == "" {
		cfg.Agent.Kind = "claude"
	}
	if cfg.Proof.WaitMs == 0 {
		cfg.Proof.WaitMs = 8000
	}
	if cfg.Link == nil {
		cfg.Link = detectLinks(mainRoot)
	}
	if len(cfg.Apps) == 0 {
		cfg.Apps = detectApps(mainRoot)
	}
	for i := range cfg.Apps {
		if cfg.Apps[i].Kind == "expo" {
			fillExpo(mainRoot, &cfg.Apps[i])
		}
	}

	return cfg
}

// shown is a line as kitt may print it: {port}, {lane} and the rest filled as expand
// does, but {db:KEY} left as written, since a database value can be a secret. The
// line that runs is the one expand gives.
func (c RepoConfig) shown(text string, app App, lane Lane) string {
	c.dbVals = nil
	return c.expand(text, app, lane)
}

// scrub puts {db:KEY} back in place of the database's values in text a command
// printed (an error, a line of its output). Values shorter than eight characters are
// left alone: they are too common in other text to tell from it.
func (c RepoConfig) scrub(text string) string {
	keys := make([]string, 0, len(c.dbVals))
	for key, value := range c.dbVals {
		if len(value) >= 8 {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return len(c.dbVals[keys[i]]) > len(c.dbVals[keys[j]]) })
	for _, key := range keys {
		text = strings.ReplaceAll(text, c.dbVals[key], "{db:"+key+"}")
	}
	return text
}

func (c RepoConfig) lanesDir(mainRoot string) string {
	if filepath.IsAbs(c.Lanes) {
		return c.Lanes
	}
	return filepath.Clean(filepath.Join(mainRoot, c.Lanes))
}

func (c RepoConfig) app(name string) *App {
	for i := range c.Apps {
		if c.Apps[i].Name == name {
			return &c.Apps[i]
		}
	}
	return nil
}

func (c RepoConfig) expo() *App {
	for i := range c.Apps {
		if c.Apps[i].Kind == "expo" {
			return &c.Apps[i]
		}
	}
	return nil
}

// portStride is how far apart two lanes' ports are. Ten leaves room for apps
// whose base ports are neighbours (3000, 3001) without one lane's web landing
// on another lane's admin.
const portStride = 10

// port is where an app listens in a lane: its base port moved up by the lane's
// slot, or the base port itself for an app all lanes share.
func (a App) port(slot int) int {
	if a.Port == 0 {
		return 0
	}
	if a.Shared || slot < 0 {
		return a.Port
	}
	return a.Port + slot*portStride
}

var placeholder = regexp.MustCompile(`\{(port|lane|slot|root|main|base|db|shots)(?::([a-zA-Z0-9_-]+))?\}`)

// expand fills {port}, {port:<app>}, {lane}, {slot}, {root}, {main}, {base} (origin/<base branch>)
// and {db:KEY}, which only withDB's config has values for: anything else stays as written.
func (c RepoConfig) expand(text string, app App, lane Lane) string {
	return placeholder.ReplaceAllStringFunc(text, func(match string) string {
		parts := placeholder.FindStringSubmatch(match)
		switch parts[1] {
		case "port":
			target := app
			if parts[2] != "" {
				other := c.app(parts[2])
				if other == nil {
					return match
				}
				target = *other
				// An app the lane does not run its own of is the main checkout's.
				if !runsOwn(lane, c, target) {
					return strconv.Itoa(target.port(0))
				}
			}
			return strconv.Itoa(target.port(lane.Slot))
		case "lane":
			return lane.Name
		case "slot":
			return strconv.Itoa(lane.Slot)
		case "root":
			return filepath.ToSlash(lane.Path)
		case "main":
			return filepath.ToSlash(lane.Main)
		case "base":
			return "origin/" + c.Base
		case "shots":
			if c.shotsDir != "" {
				return filepath.ToSlash(c.shotsDir)
			}
			return match
		case "db":
			if value, ok := c.dbVals[parts[2]]; ok {
				return value
			}
			return match
		}
		return match
	})
}

// --- Detection ---------------------------------------------------------------

func detectBase(root string) string {
	if head, err := run(root, "git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil && head != "" {
		return strings.TrimPrefix(head, "origin/")
	}
	for _, name := range []string{"main", "master"} {
		if _, err := run(root, "git", "rev-parse", "--verify", "--quiet", "origin/"+name); err == nil {
			return name
		}
	}
	return "main"
}

var envFile = regexp.MustCompile(`^\.env(\..+)?$`)

// detectLinks picks the gitignored .env files of the main checkout: what a
// fresh worktree lacks and every app needs.
func detectLinks(root string) []string {
	out, err := run(root, "git", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil
	}
	var links []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "node_modules/") || strings.Contains(line, ".claude/worktrees/") {
			continue
		}
		if envFile.MatchString(filepath.Base(line)) {
			links = append(links, line)
		}
	}
	sort.Strings(links)
	return links
}

var skipDirs = map[string]bool{
	"node_modules": true, ".git": true, "dist": true, "build": true, ".next": true, ".expo": true,
	"android": true, "ios": true, ".venv": true, "venv": true, "__pycache__": true, ".claude": true,
	"coverage": true, ".turbo": true,
}

// detectApps finds the runnable parts of a repo by their manifests: an Expo or
// web package.json, a Python backend.
func detectApps(root string) []App {
	var apps []App
	webPort := 3000

	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		rel, _ := filepath.Rel(root, dir)
		rel = filepath.ToSlash(rel)
		name := filepath.Base(dir)
		if rel == "." {
			name = filepath.Base(root)
		}

		if app, ok := detectNode(root, dir); ok {
			app.Name, app.Dir = name, rel
			if app.Kind == "web" {
				app.Port = webPort
				webPort++
			}
			apps = append(apps, app)
		} else if app, ok := detectPython(dir); ok {
			app.Name, app.Dir = name, rel
			apps = append(apps, app)
		}

		if depth >= 3 {
			return
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() && !skipDirs[entry.Name()] && !strings.HasPrefix(entry.Name(), ".") {
				walk(filepath.Join(dir, entry.Name()), depth+1)
			}
		}
	}
	walk(root, 0)

	// A web app waits to be named only where a phone app is the main thing.
	hasExpo := false
	for _, app := range apps {
		hasExpo = hasExpo || app.Kind == "expo"
	}
	backendPort := 8000
	for i := range apps {
		if apps[i].Kind == "web" && !hasExpo {
			apps[i].Lazy = false
		}
		if apps[i].Kind == "backend" && apps[i].Port != 0 {
			apps[i].Port = backendPort
			backendPort++
		}
	}

	return apps
}

// packageManager is read from the nearest lockfile from dir up to root:
// in a workspace the lockfile sits at the root, not beside the app.
func packageManager(root, dir string) (string, string) {
	for at := dir; ; at = filepath.Dir(at) {
		switch {
		case exists(filepath.Join(at, "bun.lock")) || exists(filepath.Join(at, "bun.lockb")):
			return "bun", "bunx"
		case exists(filepath.Join(at, "pnpm-lock.yaml")):
			return "pnpm", "pnpm exec"
		case exists(filepath.Join(at, "yarn.lock")):
			return "yarn", "yarn"
		case exists(filepath.Join(at, "package-lock.json")):
			return "npm", "npx"
		}
		if norm(at) == norm(root) || filepath.Dir(at) == at {
			return "npm", "npx"
		}
	}
}

func detectNode(root, dir string) (App, bool) {
	var pkg struct {
		Scripts         map[string]string `json:"scripts"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
		Workspaces      any               `json:"workspaces"`
	}
	if readJSON(filepath.Join(dir, "package.json"), &pkg) != nil {
		return App{}, false
	}
	// A workspace root runs its members; it is not an app itself.
	if pkg.Workspaces != nil || exists(filepath.Join(dir, "pnpm-workspace.yaml")) {
		return App{}, false
	}
	has := func(dep string) bool {
		_, a := pkg.Dependencies[dep]
		_, b := pkg.DevDependencies[dep]
		return a || b
	}

	pm, px := packageManager(root, dir)

	var app App
	switch {
	case has("expo"):
		app.Kind, app.Port = "expo", 8081
		app.Dev = px + " expo start --port {port}"
		if has("expo-dev-client") {
			app.Dev = px + " expo start --dev-client --port {port}"
		}
	case has("next"):
		app.Kind, app.Lazy = "web", true
		app.Dev = px + " next dev --port {port}"
	case has("vite"):
		app.Kind, app.Lazy = "web", true
		app.Dev = px + " vite --port {port}"
	default:
		// Anything else with a dev script is a service or a desktop shell: it
		// starts with that script, and its port, if it has one, is for kitt.toml.
		if _, ok := pkg.Scripts["dev"]; !ok {
			return App{}, false
		}
		app.Kind, app.Lazy = "backend", true
		app.Dev = pm + " run dev"
	}

	app.Setup = []string{pm + " install"}
	for _, script := range []string{"typecheck", "type-check", "lint", "test"} {
		if _, ok := pkg.Scripts[script]; ok {
			app.Checks = append(app.Checks, pm+" run "+script)
		}
	}

	return app, true
}

func detectPython(dir string) (App, bool) {
	for _, manifest := range []string{"requirements.txt", "pyproject.toml"} {
		data, err := os.ReadFile(filepath.Join(dir, manifest))
		if err != nil {
			continue
		}
		text := strings.ToLower(string(data))
		if !strings.Contains(text, "fastapi") && !strings.Contains(text, "django") && !strings.Contains(text, "flask") {
			continue
		}
		app := App{Kind: "backend", Port: 8000, Shared: true}
		if exists(filepath.Join(dir, "tests")) {
			app.Checks = []string{"python -m pytest -q"}
		}
		return app, true
	}
	return App{}, false
}

// fillExpo reads the deep-link scheme and Android package from app.json.
func fillExpo(root string, app *App) {
	if app.Scheme != "" && app.Package != "" && app.BundleID != "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(root, app.Dir, "app.json"))
	if err != nil {
		return
	}
	var manifest struct {
		Expo struct {
			Slug    string `json:"slug"`
			Android struct {
				Package string `json:"package"`
			} `json:"android"`
			IOS struct {
				BundleIdentifier string `json:"bundleIdentifier"`
			} `json:"ios"`
		} `json:"expo"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return
	}
	if app.Scheme == "" && manifest.Expo.Slug != "" {
		app.Scheme = "exp+" + manifest.Expo.Slug
		app.fromScheme = app.Scheme
	}
	if app.Package == "" {
		app.Package = manifest.Expo.Android.Package
		app.fromPackage = app.Package
	}
	// A package of kitt.toml's own names a variant (com.app.dev) an app.config
	// makes: app.json's bundle id is then another app's, and Package is the iOS id too.
	if app.BundleID == "" && app.Package == manifest.Expo.Android.Package {
		app.BundleID = manifest.Expo.IOS.BundleIdentifier
	}
}
