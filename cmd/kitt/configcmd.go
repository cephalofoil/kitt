package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// kitt config is the settings, for a UI to show and change (docs/contract.md):
//
//   kitt config get [--repo r]                      kitt's own settings and a repo's kitt.toml
//   kitt config set [--repo r] --etag e --ops JSON  change them, all or nothing
//   kitt config test [--repo r]                     what kitt needs, and whether it is there
//
// A repo's settings stay in its kitt.toml (docs/principles.md 6): set edits that
// file as text, so its comments and order stay, and refuses when the file
// changed since it was read (the etag) or when the result would not load.

// Field is one setting of kitt.toml a UI can edit. Only plain keys are here;
// [[app]], [[journey]], [db] and [doctor] are edited in the file.
type Field struct {
	Key     string   `json:"key"`
	Type    string   `json:"type"` // string | text | int | bool | string[] | int[] | enum
	Choices []string `json:"choices,omitempty"`
	Section string   `json:"section"`
	Label   string   `json:"label"`
	Help    string   `json:"help"`
	Example string   `json:"example,omitempty"`
	// Default says what kitt uses when the key is not set ("" for nothing).
	Default string `json:"default"`
}

type ConfigSection struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	About string `json:"about"`
}

var configSections = []ConfigSection{
	{"general", "General", "the repo's name, base branch, where lanes go, what they link and install"},
	{"agent", "Agent", "which agent a lane starts, and what it is told"},
	{"device", "Device", "the emulator, the simulator and the phone on the Wi-Fi"},
	{"stack", "Stack", "single mode: one lane at a time runs the stack"},
	{"tracker", "Tracker", "where the backlog comes from"},
	{"cloud", "Cloud", "how the project runs in a Claude cloud session (kitt:factory)"},
	{"proof", "Proof & ship", "how a lane shows it works, and how its pull request reads"},
	{"test", "Tests", "the test layers of kitt test"},
}

var configSchema = []Field{
	{Key: "name", Type: "string", Section: "general", Label: "Name", Help: "what kitt calls the repo", Default: "the folder's name"},
	{Key: "base", Type: "string", Section: "general", Label: "Base branch", Help: "the branch lanes start from and PRs go to", Example: "main", Default: "detected"},
	{Key: "lanes", Type: "string", Section: "general", Label: "Lanes folder", Help: "where the worktrees go, relative to the repo", Example: "../app-lanes", Default: "../<repo>-lanes"},
	{Key: "branch_prefix", Type: "string", Section: "general", Label: "Branch prefix", Help: "put before a new lane's branch", Example: "feat/", Default: "feat/"},
	{Key: "link", Type: "string[]", Section: "general", Label: "Linked files", Help: "gitignored files every lane links to the main checkout's (env files)", Example: "apps/mobile/.env", Default: "the .env files found"},
	{Key: "setup", Type: "string[]", Section: "general", Label: "Setup", Help: "run once in a new lane, after the apps' own", Example: "bun install"},
	{Key: "checks", Type: "string[]", Section: "general", Label: "Checks", Help: "the repo's own checks, after the apps' (kitt check)", Example: "bun run lint"},
	{Key: "acceptance", Type: "string[]", Section: "general", Label: "Acceptance files", Help: "files and folders a lane may not change: kitt check --strict refuses one that did", Example: "tests/acceptance"},
	{Key: "agent.kind", Type: "enum", Choices: []string{"claude", "opencode"}, Section: "agent", Label: "Agent", Help: "what a lane's agent starts as", Default: "claude"},
	{Key: "agent.prompt", Type: "text", Section: "agent", Label: "Prompt", Help: "what an agent put on an issue is told; {issue}, {title} and {url} are filled", Default: "kitt's: through to a pull request and a test card"},
	{Key: "agent.rules", Type: "string", Section: "agent", Label: "Rules", Help: "a file in the repo that says how work is done here; every lane's agent reads it on top of the prompt", Example: "docs/lane-rules.md"},
	{Key: "emulator.platform", Type: "enum", Choices: []string{"", "android", "ios"}, Section: "device", Label: "Platform", Help: "which device kitt drives", Default: "the one running (Android first)"},
	{Key: "emulator.serial", Type: "string", Section: "device", Label: "Android serial", Help: "the emulator's adb serial, when several run", Example: "emulator-5554"},
	{Key: "emulator.simulator", Type: "string", Section: "device", Label: "iOS simulator", Help: "the simulator's name or UDID", Example: "iPhone 16"},
	{Key: "emulator.reverse", Type: "int[]", Section: "device", Label: "Reversed ports", Help: "ports besides the apps' own the device must reach", Example: "54321"},
	{Key: "device.port", Type: "int", Section: "device", Label: "Phone relay port", Help: "the one address the phone's dev client keeps", Example: "8080", Default: "8080"},
	{Key: "stack.mode", Type: "enum", Choices: []string{"", "single"}, Section: "stack", Label: "Mode", Help: "single: one lane at a time holds the stack (ports, database)", Default: "every lane its own"},
	{Key: "stack.lease_ttl", Type: "string", Section: "stack", Label: "Lease ttl", Help: "how long a test's hard lease holds", Example: "30m"},
	{Key: "stack.keep", Type: "string[]", Section: "stack", Label: "Keep running", Help: "apps a takeover leaves running", Example: "api"},
	{Key: "tracker.kind", Type: "enum", Choices: []string{"github", "linear"}, Section: "tracker", Label: "Tracker", Help: "where issues come from", Default: "github"},
	{Key: "tracker.team", Type: "string", Section: "tracker", Label: "Linear team", Help: "the team's key", Example: "ENG"},
	{Key: "tracker.ready", Type: "string", Section: "tracker", Label: "Ready state", Help: "the state the backlog lists", Example: "Todo"},
	{Key: "tracker.status", Type: "bool", Section: "tracker", Label: "Ticket status", Help: "a board column with each lane's ticket status: Linear's state, or GitHub's open, in progress, in review, done", Default: "true"},
	{Key: "tracker.started", Type: "string", Section: "tracker", Label: "Started state", Help: "the state a new lane moves its issue to", Example: "In Progress"},
	{Key: "cloud.install", Type: "string[]", Section: "cloud", Label: "Install", Help: "what the stack needs on a cloud machine (a CLI, images): the environment's setup script", Example: "docker pull postgres:17"},
	{Key: "cloud.start", Type: "string[]", Section: "cloud", Label: "Start", Help: "brings the stack up and returns: database, api", Example: "docker compose up -d"},
	{Key: "cloud.ready", Type: "string[]", Section: "cloud", Label: "Ready", Help: "exits 0 once the stack answers", Example: "curl -fsS http://localhost:8000/health"},
	{Key: "cloud.stop", Type: "string[]", Section: "cloud", Label: "Stop", Help: "takes down what start brought up", Example: "docker compose down"},
	{Key: "cloud.stack_wait", Type: "string", Section: "cloud", Label: "Wait for the stack", Help: "how long start and ready may take together", Example: "15m", Default: "10m"},
	{Key: "cloud.checks_wait", Type: "string", Section: "cloud", Label: "Wait for the checks", Help: "how long a run waits for its pull request's checks", Example: "25m", Default: "10m"},
	{Key: "proof.mode", Type: "enum", Choices: proofModes, Section: "proof", Label: "Pictures", Help: "pictures on a lane's test card: off none, suggest the agent names one and you decide, required for every visible change", Default: "suggest"},
	{Key: "proof.guide", Type: "text", Section: "proof", Label: "Proof guide", Help: "test accounts, how to reach a screen: a file or the text", Example: "docs/proof.md"},
	{Key: "proof.wait_ms", Type: "int", Section: "proof", Label: "Wait", Help: "how long proof begin waits for the app, in ms", Default: "8000"},
	{Key: "proof.prune", Type: "bool", Section: "proof", Label: "Prune proofs", Help: "kitt rm also removes the proofs of done or canceled issues", Default: "false"},
	{Key: "proof.sheet.theme", Type: "enum", Choices: []string{"dark", "light"}, Section: "proof", Label: "Sheet look", Help: "kitt's look a proof sheet starts from", Default: "dark"},
	{Key: "proof.sheet.subject", Type: "string", Section: "proof", Label: "Sheet subject", Help: "the label of whose account a proof runs as", Example: "Athlete", Default: "Subject"},
	{Key: "proof.sheet.footer", Type: "string", Section: "proof", Label: "Sheet footer", Help: "the sheet's last line; {issue} and {version} are filled", Default: "Proof sheet for {issue}, made with kitt"},
	{Key: "proof.sheet.logo", Type: "bool", Section: "proof", Label: "Sheet wordmark", Help: "kitt's wordmark in the sheet's footer", Default: "true"},
	{Key: "proof.sheet.tokens", Type: "string", Section: "proof", Label: "Sheet tokens", Help: "a JSON file of design tokens [proof.sheet.colors] may name values of", Example: "packages/design-tokens/colors.json"},
	{Key: "ship.draft", Type: "bool", Section: "proof", Label: "Draft PRs", Help: "a lane's agent and the Push & open PR key open pull requests as drafts; kitt ship always does", Default: "false"},
	{Key: "ship.title", Type: "string", Section: "proof", Label: "PR title", Help: "kitt ship's title template", Example: "{title}"},
	{Key: "ship.body", Type: "text", Section: "proof", Label: "PR body", Help: "kitt ship's body template"},
	{Key: "test.unit", Type: "string[]", Section: "test", Label: "Unit", Help: "kitt test --unit", Example: "bun test"},
	{Key: "test.db", Type: "string[]", Section: "test", Label: "Database", Help: "kitt test --db"},
	{Key: "test.e2e", Type: "string[]", Section: "test", Label: "End to end", Help: "kitt test --e2e"},
}

func fieldOf(key string) *Field {
	for i := range configSchema {
		if configSchema[i].Key == key {
			return &configSchema[i]
		}
	}
	return nil
}

// --- get ---------------------------------------------------------------------------

type ConfigIssue struct {
	Key      string `json:"key"`
	Severity string `json:"severity"` // error | warning
	Message  string `json:"message"`
	Fix      string `json:"fix,omitempty"`
}

type ConfigApp struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Dir    string `json:"dir"`
	Port   int    `json:"port"`
	Shared bool   `json:"shared"`
	Lazy   bool   `json:"lazy"`
	Dev    string `json:"dev"`
}

type RepoSettings struct {
	Name string `json:"name"`
	Root string `json:"root"`
	// Path is the file the settings live in; Source says which: repo (its own
	// kitt.toml), home (a stand-in in kitt's folder) or detected (no file yet:
	// a change writes the repo's kitt.toml).
	Path      string            `json:"path"`
	Source    string            `json:"source"`
	Etag      string            `json:"etag"`
	Sections  []ConfigSection   `json:"sections"`
	Schema    []Field           `json:"schema"`
	Values    map[string]any    `json:"values"`
	Effective map[string]any    `json:"effective"`
	Apps      []ConfigApp       `json:"apps"`
	Issues    []ConfigIssue     `json:"issues"`
	Counts    map[string]int    `json:"counts"`
	Secrets   map[string]Secret `json:"secrets"`
}

type Secret struct {
	Present bool   `json:"present"`
	Source  string `json:"source"`
	// Set is the kitt call that sets it, run in a terminal (it reads without echo).
	Set []string `json:"set"`
}

type KittSettings struct {
	Home string `json:"home"`
	// Herdr is what kitt was told to use (app, tui, auto), Using the one it uses now.
	Herdr string           `json:"herdr"`
	Using string           `json:"using"`
	Repos []RegisteredRepo `json:"repos"`
	// Mod says whether the herdr app's kitt mod is installed and current.
	Mod ModState `json:"mod"`
}

type RegisteredRepo struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source"`
}

type ConfigGet struct {
	V       int           `json:"v"`
	OK      bool          `json:"ok"`
	Message string        `json:"message,omitempty"`
	Kitt    KittSettings  `json:"kitt"`
	Repo    *RepoSettings `json:"repo"`
}

func cmdConfig(args []string) error {
	rest, opts := flags(args)
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	var out any
	switch sub {
	case "get":
		out = configGet(opts["repo"])
	case "set":
		out = configSet(opts["repo"], opts["etag"], opts["ops"])
	case "test":
		out = configTest(opts["repo"])
	default:
		return fail("usage: kitt config get|set|test [--repo r] (set: --etag e --ops JSON)")
	}
	data, _ := json.Marshal(out)
	fmt.Println(string(data))
	if r, ok := out.(ConfigSetResult); ok && !r.OK {
		os.Exit(1)
	}
	return nil
}

func kittSettings() KittSettings {
	g := loadGlobal()
	mode, _ := herdrMode()
	using := "none"
	if b := herdrNow(); b != nil {
		using = b.kind()
	}
	k := KittSettings{Home: configDir(), Herdr: mode, Using: using, Repos: []RegisteredRepo{}, Mod: modState()}
	for _, repo := range g.Repos {
		k.Repos = append(k.Repos, RegisteredRepo{Name: repo.Name, Path: repo.Path, Source: settingsSource(repo.Path)})
	}
	return k
}

// settingsFile is the file a repo's settings are read from and written to, and
// which it is: the repo's own kitt.toml, the stand-in in kitt's home, or none
// yet (then the repo's own is written).
func settingsFile(root string) (string, string) {
	own := filepath.Join(root, "kitt.toml")
	if _, err := os.Stat(own); err == nil {
		return own, "repo"
	}
	home := filepath.Join(configDir(), "repos", filepath.Base(root)+".toml")
	if _, err := os.Stat(home); err == nil {
		return home, "home"
	}
	return own, "detected"
}

func settingsSource(root string) string {
	_, source := settingsFile(root)
	return source
}

func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func configGet(repoName string) ConfigGet {
	out := ConfigGet{V: viewVersion, OK: true, Kitt: kittSettings()}
	if repoName == "" && len(out.Kitt.Repos) > 0 {
		repoName = out.Kitt.Repos[0].Name
	}
	if repoName == "" {
		return out
	}
	repo, err := findRepo(repoName)
	if err != nil {
		out.OK, out.Message = false, err.Error()
		return out
	}
	out.Repo = repoSettings(repo)
	return out
}

func repoSettings(repo RepoRef) *RepoSettings {
	path, source := settingsFile(repo.Path)
	rs := &RepoSettings{Name: repo.Name, Root: repo.Path, Path: path, Source: source, Sections: configSections, Schema: configSchema,
		Values: map[string]any{}, Effective: map[string]any{}, Apps: []ConfigApp{}, Issues: []ConfigIssue{}, Counts: map[string]int{}}
	data, err := os.ReadFile(path)
	if err == nil {
		rs.Etag = etagOf(data)
		var raw map[string]any
		if _, err := toml.Decode(string(data), &raw); err != nil {
			rs.Issues = append(rs.Issues, ConfigIssue{Severity: "error", Message: "kitt.toml does not load: " + err.Error(), Fix: "fix the file by hand; kitt uses what it detects meanwhile"})
		} else {
			for _, f := range configSchema {
				if value, ok := lookupKey(raw, f.Key); ok {
					rs.Values[f.Key] = value
				}
			}
			for _, table := range []string{"app", "journey"} {
				if list, ok := raw[table].([]map[string]any); ok {
					rs.Counts[table] = len(list)
				}
			}
			if _, ok := raw["db"]; ok {
				rs.Counts["db"] = 1
			}
			rs.Issues = append(rs.Issues, fileIssues(string(data))...)
		}
	} else {
		rs.Etag = ""
	}
	cfg := loadRepoConfig(repo.Path, "")
	eff := map[string]any{
		"name": cfg.Name, "base": cfg.Base, "lanes": cfg.Lanes, "branch_prefix": cfg.BranchPrefix, "link": orEmpty(cfg.Link),
		"setup": orEmpty(cfg.Setup), "checks": orEmpty(cfg.Checks), "acceptance": orEmpty(cfg.Acceptance), "agent.kind": cfg.Agent.Kind, "agent.prompt": cfg.Agent.Prompt, "agent.rules": cfg.Agent.Rules,
		"emulator.platform": cfg.Emulator.Platform, "emulator.serial": cfg.Emulator.Serial, "emulator.simulator": cfg.Emulator.Simulator,
		"emulator.reverse": orEmptyInts(cfg.Emulator.Reverse), "device.port": cfg.Device.port(), "stack.mode": cfg.Stack.Mode,
		"stack.lease_ttl": cfg.Stack.LeaseTTL, "stack.keep": orEmpty(cfg.Stack.Keep), "tracker.kind": cfg.Tracker.Kind, "tracker.team": cfg.Tracker.Team,
		"tracker.ready": cfg.Tracker.Ready, "tracker.started": cfg.Tracker.Started, "tracker.status": cfg.Tracker.Status, "proof.mode": cfg.Proof.mode(), "proof.guide": cfg.Proof.Guide, "proof.wait_ms": cfg.Proof.WaitMs, "proof.prune": cfg.Proof.Prune,
		"proof.sheet.theme": orText(cfg.Proof.Sheet.Theme, "dark"), "proof.sheet.subject": orText(cfg.Proof.Sheet.Subject, "Subject"),
		"proof.sheet.footer": cfg.Proof.Sheet.Footer, "proof.sheet.logo": cfg.Proof.Sheet.Logo == nil || *cfg.Proof.Sheet.Logo, "proof.sheet.tokens": cfg.Proof.Sheet.Tokens,
		"ship.draft": cfg.Ship.Draft, "ship.title": cfg.Ship.Title, "ship.body": cfg.Ship.Body, "cloud.install": orEmpty(cfg.Cloud.Install), "cloud.start": orEmpty(cfg.Cloud.Start), "cloud.ready": orEmpty(cfg.Cloud.Ready), "cloud.stop": orEmpty(cfg.Cloud.Stop),
		"cloud.stack_wait": orText(cfg.Cloud.StackWait, "10m"), "cloud.checks_wait": orText(cfg.Cloud.ChecksWait, "10m"), "test.unit": orEmpty(cfg.Test.Unit), "test.db": orEmpty(cfg.Test.DB), "test.e2e": orEmpty(cfg.Test.E2E),
	}
	rs.Effective = eff
	for _, app := range cfg.Apps {
		rs.Apps = append(rs.Apps, ConfigApp{Name: app.Name, Kind: app.Kind, Dir: app.Dir, Port: app.Port, Shared: app.Shared, Lazy: app.Lazy, Dev: app.Dev})
	}
	rs.Issues = append(rs.Issues, configIssues(cfg)...)
	_, keySource, keyErr := linearKey()
	rs.Secrets = map[string]Secret{"linear": {Present: keyErr == nil, Source: orText(keySource, "none"), Set: []string{"tracker", "login", "--repo", repo.Name}}}
	return rs
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func orEmptyInts(list []int) []int {
	if list == nil {
		return []int{}
	}
	return list
}

// lookupKey finds "agent.kind" in decoded TOML.
func lookupKey(raw map[string]any, key string) (any, bool) {
	section, name, nested := strings.Cut(key, ".")
	if !nested {
		v, ok := raw[key]
		return v, ok
	}
	table, ok := raw[section].(map[string]any)
	if !ok {
		return nil, false
	}
	v, ok := table[name]
	return v, ok
}

// fileIssues are what is wrong with the text of a kitt.toml that is valid TOML: a
// value of the wrong type (kitt then takes nothing from the file) and keys kitt
// does not know, which it would pass over without a word.
func fileIssues(text string) []ConfigIssue {
	var cfg RepoConfig
	meta, err := toml.Decode(text, &cfg)
	if err != nil {
		return []ConfigIssue{{Severity: "error", Message: "kitt.toml does not load: " + err.Error(), Fix: "fix the file by hand; kitt uses what it detects meanwhile"}}
	}
	var issues []ConfigIssue
	seen := map[string]bool{}
	for _, key := range meta.Undecoded() {
		name := key.String()
		// These sections name an unknown key themselves, as an error (configIssues).
		if slices.Contains([]string{"db", "tracker", "test", "ship", "journey", "cloud"}, key[0]) || strings.HasPrefix(name, "proof.sheet") || seen[name] {
			continue
		}
		seen[name] = true
		issues = append(issues, ConfigIssue{Key: name, Severity: "warning", Message: "kitt does not know the key " + name + " and ignores it", Fix: "correct its name or remove it"})
	}
	return issues
}

// configIssues are what keeps a repo's settings from working, as kitt sees them.
func configIssues(cfg RepoConfig) []ConfigIssue {
	var issues []ConfigIssue
	add := func(key string, err error) {
		if err != nil {
			issues = append(issues, ConfigIssue{Key: key, Severity: "error", Message: strings.TrimPrefix(err.Error(), "kitt: ")})
		}
	}
	add("db", cfg.DBErr)
	add("tracker.kind", cfg.TrackerErr)
	add("test.unit", cfg.TestErr)
	add("ship.title", cfg.ShipErr)
	add("journey", cfg.JourneyErr)
	add("cloud", cfg.CloudErr)
	add("agent.rules", cfg.RulesErr)
	add("proof.mode", cfg.ProofErr)
	add("proof.sheet", cfg.SheetErr)
	// A library or a CLI has nothing to run: its own checks are what a lane needs of it.
	if len(cfg.Apps) == 0 && len(cfg.Checks) == 0 {
		issues = append(issues, ConfigIssue{Key: "app", Severity: "warning", Message: "kitt found no app to run", Fix: "add an [[app]] to kitt.toml (kitt init writes one)"})
	}
	ports := map[int]string{}
	for _, app := range cfg.Apps {
		if app.Port == 0 {
			continue
		}
		if other, ok := ports[app.Port]; ok {
			issues = append(issues, ConfigIssue{Key: "app", Severity: "error", Message: fmt.Sprintf("%s and %s both listen on %d", other, app.Name, app.Port)})
		}
		ports[app.Port] = app.Name
	}
	for _, note := range cfg.Notes {
		issues = append(issues, ConfigIssue{Severity: "warning", Message: note})
	}
	return issues
}

// --- set ---------------------------------------------------------------------------

// ConfigOp is one change: set or unset a kitt.toml key, or one of kitt's own
// settings (herdr, repo.add, repo.remove).
type ConfigOp struct {
	Op    string          `json:"op"`
	Key   string          `json:"key,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	Path  string          `json:"path,omitempty"`
	Name  string          `json:"name,omitempty"`
}

type ConfigSetResult struct {
	V       int           `json:"v"`
	OK      bool          `json:"ok"`
	Message string        `json:"message"`
	Changed []string      `json:"changed"`
	Etag    string        `json:"etag"`
	Issues  []ConfigIssue `json:"issues"`
	// Stale says the file changed since it was read: read it again.
	Stale bool `json:"stale"`
}

func configSet(repoName, etag, opsJSON string) ConfigSetResult {
	res := ConfigSetResult{V: viewVersion, Changed: []string{}, Issues: []ConfigIssue{}}
	var ops []ConfigOp
	if err := json.Unmarshal([]byte(opsJSON), &ops); err != nil {
		res.Message = "--ops is not a JSON list of changes: " + err.Error()
		return res
	}
	var fileOps []ConfigOp
	for _, op := range ops {
		switch op.Op {
		case "herdr", "repo.add", "repo.remove":
			if msg, err := globalOp(op); err != nil {
				res.Message = err.Error()
				return res
			} else {
				res.Changed = append(res.Changed, msg)
			}
		case "set", "unset":
			fileOps = append(fileOps, op)
		default:
			res.Message = "unknown change " + op.Op
			return res
		}
	}
	if len(fileOps) == 0 {
		res.OK, res.Message = true, changedText(res.Changed)
		return res
	}
	repo, err := findRepo(repoName)
	if err != nil {
		res.Message = err.Error()
		return res
	}
	path, _ := settingsFile(repo.Path)
	// One writer at a time: the read, the etag check and the write are one step.
	_ = locked("settings", func() error {
		res = writeSettings(res, path, etag, fileOps)
		return nil
	})
	if res.OK && len(res.Issues) == 0 {
		res.Issues = configIssues(loadRepoConfig(repo.Path, ""))
	}
	return res
}

// writeSettings applies the file's changes to its text and writes it, or says
// why it did not.
func writeSettings(res ConfigSetResult, path, etag string, fileOps []ConfigOp) ConfigSetResult {
	before, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		res.Message = err.Error()
		return res
	}
	if current := etagOfFile(before, err); current != etag {
		res.Stale, res.Etag, res.Message = true, current, "kitt.toml changed since it was read: nothing written, read it again"
		return res
	}
	text := string(before)
	for _, op := range fileOps {
		field := fieldOf(op.Key)
		if field == nil {
			res.Message = op.Key + " is not a setting kitt edits"
			return res
		}
		// The key's table is everything before its last dot: proof.sheet.theme is theme in [proof.sheet].
		section, key := "", op.Key
		if at := strings.LastIndex(op.Key, "."); at >= 0 {
			section, key = op.Key[:at], op.Key[at+1:]
		}
		if op.Op == "unset" {
			text = unsetTOMLKey(text, section, key)
		} else {
			value, err := tomlValue(*field, op.Value)
			if err != nil {
				res.Message = op.Key + ": " + err.Error()
				return res
			}
			text, err = setTOMLKey(text, section, key, value)
			if err != nil {
				res.Message = op.Key + ": " + err.Error()
				return res
			}
		}
		res.Changed = append(res.Changed, op.Key)
	}
	if text == string(before) {
		res.OK, res.Etag, res.Message = true, etag, "nothing changed"
		return res
	}
	// The result must load, and must not have problems the file did not have.
	var cfg RepoConfig
	if _, err := toml.Decode(text, &cfg); err != nil {
		res.Message = "nothing written: the result would not load: " + err.Error()
		return res
	}
	if problem := firstNew(text, string(before)); problem != "" {
		res.Message = "nothing written: " + problem
		return res
	}
	if len(before) > 0 {
		if err := os.WriteFile(path+".bak", before, 0o644); err != nil {
			res.Message = err.Error()
			return res
		}
	}
	if err := writeAtomic(path, []byte(text)); err != nil {
		res.Message = err.Error()
		return res
	}
	poke()
	res.OK, res.Etag = true, etagOf([]byte(text))
	res.Message = "saved " + changedText(res.Changed) + " in " + path
	res.Issues = []ConfigIssue{}
	return res
}

func etagOfFile(data []byte, err error) string {
	if err != nil {
		return ""
	}
	return etagOf(data)
}

func changedText(changed []string) string {
	if len(changed) == 0 {
		return "nothing"
	}
	return strings.Join(changed, ", ")
}

// firstNew is a problem the edited file has and the old one did not.
func firstNew(after, before string) string {
	problems := func(text string) []string {
		var cfg RepoConfig
		meta, err := toml.Decode(text, &cfg)
		if err != nil {
			return []string{err.Error()}
		}
		var out []string
		for _, err := range []error{checkDB(cfg.DB, meta), checkTracker(&cfg.Tracker, meta), unknownKeys(meta, "test"), unknownKeys(meta, "ship"), checkJourneys(cfg.Journeys, meta), checkCloud(cfg.Cloud, cfg.Apps, meta)} {
			if err != nil {
				out = append(out, strings.TrimPrefix(err.Error(), "kitt: "))
			}
		}
		return out
	}
	old := problems(before)
	for _, problem := range problems(after) {
		if !slices.Contains(old, problem) {
			return problem
		}
	}
	return ""
}

func globalOp(op ConfigOp) (string, error) {
	var value string
	if len(op.Value) > 0 {
		_ = json.Unmarshal(op.Value, &value)
	}
	var args []string
	switch op.Op {
	case "herdr":
		if !validHerdrMode(value) {
			return "", fail("herdr takes app, tui or auto, not %q", value)
		}
		args = []string{"herdr", "use", value}
	case "repo.add":
		if op.Path == "" {
			return "", fail("repo.add needs a path")
		}
		args = []string{"repo", "add", op.Path}
	case "repo.remove":
		if op.Name == "" {
			return "", fail("repo.remove needs a name")
		}
		args = []string{"repo", "rm", op.Name}
	}
	exe, _ := os.Executable()
	out, err := exec.Command(exe, args...).CombinedOutput()
	lines := outputLines(string(out))
	if err != nil {
		if len(lines) > 0 {
			return "", fail("%s", strings.TrimPrefix(lines[len(lines)-1], "kitt: "))
		}
		return "", err
	}
	poke()
	return op.Op, nil
}

// tomlValue checks a value against its field and writes it as TOML.
func tomlValue(f Field, raw json.RawMessage) (string, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", fail("not a value: %s", string(raw))
	}
	switch f.Type {
	case "string", "text":
		s, ok := v.(string)
		if !ok {
			return "", fail("takes text")
		}
		return encodeTOML(s)
	case "enum":
		s, ok := v.(string)
		if !ok || !slices.Contains(f.Choices, s) {
			return "", fail("takes one of %s", strings.Join(f.Choices, ", "))
		}
		return encodeTOML(s)
	case "int":
		n, err := toInt(v)
		if err != nil {
			return "", err
		}
		return strconv.Itoa(n), nil
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return "", fail("takes on or off")
		}
		return strconv.FormatBool(b), nil
	case "string[]":
		list, ok := v.([]any)
		if !ok {
			return "", fail("takes a list of text")
		}
		var items []string
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return "", fail("takes a list of text")
			}
			items = append(items, s)
		}
		if items == nil {
			items = []string{}
		}
		return encodeTOML(items)
	case "int[]":
		list, ok := v.([]any)
		if !ok {
			return "", fail("takes a list of numbers")
		}
		items := []int{}
		for _, item := range list {
			n, err := toInt(item)
			if err != nil {
				return "", err
			}
			items = append(items, n)
		}
		return encodeTOML(items)
	}
	return "", fail("cannot be set here")
}

func toInt(v any) (int, error) {
	switch n := v.(type) {
	case float64:
		if n != float64(int(n)) {
			return 0, fail("takes a whole number")
		}
		return int(n), nil
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil {
			return 0, fail("takes a whole number")
		}
		return i, nil
	}
	return 0, fail("takes a whole number")
}

// encodeTOML writes one value as TOML, through the encoder kitt reads with.
func encodeTOML(v any) (string, error) {
	var b strings.Builder
	if err := toml.NewEncoder(&b).Encode(map[string]any{"v": v}); err != nil {
		return "", err
	}
	line := strings.TrimSpace(b.String())
	value, ok := strings.CutPrefix(line, "v = ")
	if !ok {
		return "", fail("cannot write %v", v)
	}
	return value, nil
}

// --- editing kitt.toml as text ---------------------------------------------------------

var (
	tableLine      = regexp.MustCompile(`^\s*\[\s*([A-Za-z0-9_.\-]+)\s*\]\s*(#.*)?$`)
	arrayTableLine = regexp.MustCompile(`^\s*\[\[`)
)

// tomlSpan is where a key's line(s) are in the file, by line index (end excluded).
type tomlSpan struct{ start, end int }

// findTOMLKey finds a plain key in a table ("" for the top) and how many lines
// its value takes. tableEnd is where the table's last key line ends.
func findTOMLKey(lines []string, section, key string) (span tomlSpan, found bool, tableAt, tableEnd int, tableFound bool) {
	current := ""
	inArray := false
	tableAt, tableEnd = -1, -1
	if section == "" {
		tableFound, tableAt = true, -1
	}
	keyRe := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=`)
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if arrayTableLine.MatchString(line) {
			current, inArray = "", true
			continue
		}
		if m := tableLine.FindStringSubmatch(line); m != nil {
			current, inArray = m[1], false
			if current == section && section != "" {
				tableFound, tableAt, tableEnd = true, i, i+1
			}
			continue
		}
		if inArray || current != section {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			end := i + valueLines(lines, i)
			if keyRe.MatchString(line) {
				return tomlSpan{i, end}, true, tableAt, end, tableFound
			}
			tableEnd = end
			i = end - 1
		}
	}
	return tomlSpan{}, false, tableAt, tableEnd, tableFound
}

// valueLines is how many lines the key at line i takes: one, or more for an
// array or a multi-line string that runs on.
func valueLines(lines []string, i int) int {
	_, value, ok := strings.Cut(lines[i], "=")
	if !ok {
		return 1
	}
	value = strings.TrimSpace(value)
	for _, quote := range []string{`"""`, `'''`} {
		if strings.HasPrefix(value, quote) {
			if strings.Count(value, quote) >= 2 {
				return 1
			}
			for j := i + 1; j < len(lines); j++ {
				if strings.Contains(lines[j], quote) {
					return j - i + 1
				}
			}
			return len(lines) - i
		}
	}
	if strings.HasPrefix(value, "[") {
		depth := 0
		for j := i; j < len(lines); j++ {
			text := lines[j]
			if j == i {
				text = value
			}
			depth += bracketDepth(text)
			if depth <= 0 {
				return j - i + 1
			}
		}
		return len(lines) - i
	}
	return 1
}

// bracketDepth counts [ and ] outside strings and comments.
func bracketDepth(s string) int {
	depth := 0
	var quote rune
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#':
			return depth
		case r == '[':
			depth++
		case r == ']':
			depth--
		}
	}
	return depth
}

func setTOMLKey(text, section, key, value string) (string, error) {
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		lines = nil
	}
	line := key + " = " + value
	span, found, _, tableEnd, tableFound := findTOMLKey(lines, section, key)
	switch {
	case found:
		lines = slices.Replace(lines, span.start, span.end, line)
	case tableFound && section == "":
		// A top-level key goes before the first table, after the last top-level key.
		at := tableEnd
		if at < 0 {
			at = 0
			for at < len(lines) && (strings.TrimSpace(lines[at]) == "" || strings.HasPrefix(strings.TrimSpace(lines[at]), "#")) && !tableLine.MatchString(lines[at]) {
				at++
			}
			// Leading comments stay above; the key goes right after them.
		}
		lines = slices.Insert(lines, at, line)
	case tableFound:
		lines = slices.Insert(lines, tableEnd, line)
	default:
		for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
			lines = lines[:len(lines)-1]
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "["+section+"]", line)
	}
	out := strings.Join(lines, newline)
	if !strings.HasSuffix(out, newline) {
		out += newline
	}
	return out, nil
}

func unsetTOMLKey(text, section, key string) string {
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	span, found, _, _, _ := findTOMLKey(lines, section, key)
	if !found {
		return text
	}
	lines = slices.Delete(lines, span.start, span.end)
	return strings.Join(lines, newline)
}

// --- test --------------------------------------------------------------------------

type ConfigCheck struct {
	Section  string `json:"section"`
	ID       string `json:"id"`
	OK       bool   `json:"ok"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix,omitempty"`
}

type ConfigTestResult struct {
	V      int           `json:"v"`
	OK     bool          `json:"ok"`
	Checks []ConfigCheck `json:"checks"`
}

func configTest(repoName string) ConfigTestResult {
	res := ConfigTestResult{V: viewVersion, OK: true, Checks: []ConfigCheck{}}
	add := func(c ConfigCheck) {
		if c.Severity == "" {
			c.Severity = "error"
		}
		if !c.OK && c.Severity == "error" {
			res.OK = false
		}
		res.Checks = append(res.Checks, c)
	}
	for _, t := range []struct{ name, why, fix, severity string }{
		{"git", "worktrees", "install git", "error"},
		{"gh", "issues and pull requests", "install the GitHub CLI and run gh auth login", "error"},
		{"herdr-app", "the herdr app: spaces and agents", "install the herdr app", "warning"},
		{"hc", "herdr-core, the app's terminals", "comes with the herdr app", "warning"},
		{"adb", "the Android emulator", "install Android's platform-tools", "warning"},
	} {
		path := toolPath(t.name)
		c := ConfigCheck{Section: "tools", ID: t.name, OK: path != "", Severity: t.severity, Detail: t.why}
		if path != "" {
			c.Detail += " · " + path
		} else {
			c.Fix = t.fix
		}
		add(c)
	}
	st := currentServeStatus()
	add(ConfigCheck{Section: "kitt", ID: "serve", OK: st.Running, Severity: "warning",
		Detail: map[bool]string{true: fmt.Sprintf("keeps the dashboard current (pid %d)", st.PID), false: "not running: the dashboard starts it"}[st.Running]})
	mod := modState()
	modCheck := ConfigCheck{Section: "kitt", ID: "herdr mod", OK: mod.Installed && mod.Current, Severity: "warning", Detail: mod.Detail}
	if !modCheck.OK {
		modCheck.Fix = "kitt herdr install"
	}
	add(modCheck)
	if len(loadGlobal().Repos) == 0 {
		add(ConfigCheck{Section: "kitt", ID: "repos", OK: false, Detail: "no repo registered", Fix: "kitt repo add, inside a repo"})
	}
	if repoName == "" {
		if repos := loadGlobal().Repos; len(repos) > 0 {
			repoName = repos[0].Name
		}
	}
	if repoName != "" {
		repo, err := findRepo(repoName)
		if err != nil {
			add(ConfigCheck{Section: "repo", ID: repoName, OK: false, Detail: err.Error()})
			return res
		}
		rs := repoSettings(repo)
		add(ConfigCheck{Section: "repo", ID: "kitt.toml", OK: rs.Source != "detected", Severity: "warning",
			Detail: map[string]string{"repo": "the repo's own: " + rs.Path, "home": "a stand-in in kitt's folder: " + rs.Path, "detected": "none: kitt uses what it detects"}[rs.Source],
			Fix:    map[bool]string{true: "", false: "kitt init, or save a setting here"}[rs.Source != "detected"]})
		for _, issue := range rs.Issues {
			add(ConfigCheck{Section: "repo", ID: orText(issue.Key, "kitt.toml"), OK: false, Severity: issue.Severity, Detail: issue.Message, Fix: issue.Fix})
		}
		if len(rs.Issues) == 0 {
			add(ConfigCheck{Section: "repo", ID: "settings", OK: true, Detail: fmt.Sprintf("%d apps, no problem found", len(rs.Apps))})
		}
		cfg := loadRepoConfig(repo.Path, "")
		if cfg.Tracker.linear() {
			key := rs.Secrets["linear"]
			add(ConfigCheck{Section: "repo", ID: "linear key", OK: key.Present, Detail: "the backlog reads Linear with it · " + key.Source, Fix: "kitt tracker login"})
		}
	}
	return res
}
