package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// DBCfg is a repo's `[db]` section: the database a lane's apps talk to, started
// and read through one driver. kind "supabase" runs the Supabase CLI; kind
// "command" runs the repo's own lines (a Compose Postgres, anything).
type DBCfg struct {
	Kind string `toml:"kind"`
	// Dir is where the database project lives, relative to the lane's root.
	Dir string `toml:"dir"`
	// Seed lines run from the lane's root; Check lines exit 0 when the seed is there.
	Seed  []string `toml:"seed"`
	Check []string `toml:"check"`
	// Local are exact host names or IP addresses kitt treats as this machine's own beside
	// loopback (a compose service name, a box on the LAN); any other database host is hosted.
	Local []string `toml:"local"`
	// HostedEnv is added to the env of apps started with --hosted (read-only
	// options such as PGOPTIONS): best effort, only clients that honour it.
	HostedEnv map[string]string `toml:"hosted_env"`
	// Up, Down, Status and Env are the command kind's lines. Status exits 0 when
	// the database is up; Env prints KEY=VALUE lines for {db:KEY}.
	Up     string `toml:"up"`
	Down   string `toml:"down"`
	Status string `toml:"status"`
	Env    string `toml:"env"`
	// Reset wipes the database and brings it to this lane's migrations and seed;
	// Dump writes its data to the path {dump}. Both are optional: without Reset
	// kitt never resets this database.
	// Under kind = "supabase" it replaces `supabase db reset --local`, for a repo whose migrations do not replay from scratch.
	Reset string `toml:"reset"`
	Dump  string `toml:"dump"`
	// Follow is "stack" (the database is put right whenever a lane takes the
	// stack) or "manual"; unset it is "stack" in single mode.
	Follow string `toml:"follow"`
	// Snapshot (default true) dumps the data once, before the first destructive reset.
	Snapshot *bool `toml:"snapshot"`
}

const (
	dbSupabase = "supabase"
	dbCommand  = "command"
)

func (d DBCfg) dir() string {
	if d.Dir == "" {
		return "."
	}
	return d.Dir
}

// validate says what is wrong with a [db] section, in the words of the file.
func (d DBCfg) validate() error {
	switch d.Kind {
	case dbSupabase:
		for key, line := range map[string]string{"up": d.Up, "down": d.Down, "status": d.Status, "env": d.Env, "dump": d.Dump} {
			if line != "" {
				return fail("[db] %s is only for kind = \"command\"; kind = \"supabase\" runs the Supabase CLI", key)
			}
		}
	case dbCommand:
		for _, need := range []struct{ key, line string }{{"up", d.Up}, {"down", d.Down}, {"status", d.Status}} {
			if need.line == "" {
				return fail("[db] kind = \"command\" needs `%s`, the command line that %s", need.key, map[string]string{
					"up": "starts the database", "down": "stops it", "status": "exits 0 when it is up"}[need.key])
			}
		}
	case "":
		return fail("[db] needs kind = \"supabase\" or \"command\"")
	default:
		return fail("[db] kind %q is not known: use \"supabase\" or \"command\"", d.Kind)
	}
	if d.Dump != "" && !strings.Contains(d.Dump, "{dump}") {
		return fail("[db] dump needs {dump}, the path kitt gives it: dump = \"pg_dump --data-only -f {dump} ...\"")
	}
	switch d.Follow {
	case "", "stack", "manual":
	default:
		return fail("[db] follow %q is not known: use \"stack\" or \"manual\"", d.Follow)
	}
	for _, host := range d.Local {
		if host == "" || strings.ContainsAny(host, "*?[]") {
			return fail("[db] local entry %q is not allowed: local names exact host names or IP addresses, no wildcard", host)
		}
	}
	return nil
}

// checkDB validates [db] and names a key under it that kitt does not know.
func checkDB(db *DBCfg, meta toml.MetaData) error {
	for _, key := range meta.Undecoded() {
		if len(key) > 0 && key[0] == "db" {
			return fail("[db] has a key kitt does not know: %s", key.String())
		}
	}
	if db == nil {
		return nil
	}
	return db.validate()
}

// dbDriver is the boundary to a database: what kitt asks of Supabase's CLI or of the repo's own lines.
type dbDriver interface {
	up() error
	down() error
	isUp() bool
	// env is the database's own key=value output (API_URL, DB_URL, ...), for {db:KEY};
	// errDBDown while the database is not up.
	env() (map[string]string, error)
	// pending lists the migrations of this lane the database has not applied; known is false where the driver cannot say.
	pending() (names []string, known bool, err error)
	// canReset says whether this database can be reset at all (a command database needs a `reset` line).
	canReset() bool
	// reset wipes it and applies this lane's migrations and seed.sql-style data.
	reset() error
	// migrateUp applies the lane's pending migrations without wiping anything.
	migrateUp() error
	// dump writes the data (no schema) to path.
	dump(path string) error
}

// dbDriverFor is swapped in tests: nothing in a test calls the real CLI.
var dbDriverFor = newDBDriver

func newDBDriver(cfg DBCfg, lane Lane) dbDriver {
	dir := filepath.Join(lane.Path, filepath.FromSlash(cfg.dir()))
	if cfg.Kind == dbSupabase {
		return supabaseDriver{dir: dir, resetLine: cfg.Reset}
	}
	return commandDriver{dir: dir, cfg: cfg}
}

// repoLine runs one of the repo's own lines; tests swap it for a recorder.
var repoLine = func(dir, line string) error { return commandDriver{dir: dir}.runLine(line) }

// supabaseCLI runs the Supabase CLI; tests swap it for a recorder.
var supabaseCLI = runTimeout

type supabaseDriver struct {
	dir string
	// resetLine, when set, replaces `supabase db reset --local`.
	resetLine string
}

func (d supabaseDriver) up() error {
	_, err := supabaseCLI(d.dir, 10*time.Minute, "supabase", "start")
	return err
}

func (d supabaseDriver) down() error {
	_, err := supabaseCLI(d.dir, 5*time.Minute, "supabase", "stop")
	return err
}

func (d supabaseDriver) isUp() bool {
	_, err := supabaseCLI(d.dir, 30*time.Second, "supabase", "status", "-o", "env")
	return err == nil
}

func (d supabaseDriver) env() (map[string]string, error) {
	out, err := supabaseCLI(d.dir, 30*time.Second, "supabase", "status", "-o", "env")
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", errDBDown, err)
	}
	return parseDBEnv(out), nil
}

func (d supabaseDriver) pending() ([]string, bool, error) {
	out, err := supabaseCLI(d.dir, 30*time.Second, "supabase", "migration", "list", "--local")
	if err != nil {
		return nil, true, err
	}
	return parseMigrationList(out), true, nil
}

func (d supabaseDriver) canReset() bool { return true }

func (d supabaseDriver) reset() error {
	if d.resetLine != "" {
		return repoLine(d.dir, d.resetLine)
	}
	_, err := supabaseCLI(d.dir, 10*time.Minute, "supabase", "db", "reset", "--local")
	return err
}

func (d supabaseDriver) migrateUp() error {
	_, err := supabaseCLI(d.dir, 10*time.Minute, "supabase", "migration", "up", "--local")
	return err
}

func (d supabaseDriver) dump(path string) error {
	_, err := supabaseCLI(d.dir, 10*time.Minute, "supabase", "db", "dump", "--local", "--data-only", "-f", path)
	return err
}

type commandDriver struct {
	dir string
	cfg DBCfg
}

func (d commandDriver) up() error   { return d.runLine(d.cfg.Up) }
func (d commandDriver) down() error { return d.runLine(d.cfg.Down) }
func (d commandDriver) isUp() bool  { return d.runLine(d.cfg.Status) == nil }

func (d commandDriver) env() (map[string]string, error) {
	if !d.isUp() {
		return nil, errDBDown
	}
	if d.cfg.Env == "" {
		return nil, fail("[db] has no `env` line, so {db:KEY} has nothing to read: add one that prints KEY=VALUE lines")
	}
	warnSemicolon(d.cfg.Env)
	cmd := shell(d.dir, d.cfg.Env)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fail("[db] env line failed: %s", lastLines(orText(errb.String(), err.Error()), errorTail))
	}
	return parseDBEnv(out.String()), nil
}

func (d commandDriver) canReset() bool { return d.cfg.Reset != "" }
func (d commandDriver) reset() error   { return d.runLine(d.cfg.Reset) }
func (d commandDriver) migrateUp() error {
	return fail("[db] kind = \"command\" has no way to apply migrations on their own")
}

func (d commandDriver) dump(path string) error {
	if d.cfg.Dump == "" {
		return fail("[db] has no `dump` line")
	}
	return d.runLine(strings.ReplaceAll(d.cfg.Dump, "{dump}", path))
}

func (d commandDriver) pending() ([]string, bool, error) { return nil, false, nil }

func (d commandDriver) runLine(line string) error {
	warnSemicolon(line)
	out, err := shell(d.dir, line).CombinedOutput()
	if err != nil {
		return fail("%s: %s", line, lastLines(orText(string(out), err.Error()), errorTail))
	}
	return nil
}

var dbEnvLine = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)

// parseDBEnv reads KEY=VALUE lines and skips whatever else a CLI prints around them.
func parseDBEnv(out string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if m := dbEnvLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			env[m[1]] = strings.Trim(strings.TrimSpace(m[2]), `"'`)
		}
	}
	return env
}

// parseMigrationList reads `supabase migration list --local`, as the table or as
// JSON: a migration with a local file and nothing applied is pending.
func parseMigrationList(out string) []string {
	var pending []string
	if i := strings.Index(out, "{"); i >= 0 && strings.Contains(out, `"migrations"`) {
		var doc struct {
			Migrations []struct{ Local, Remote string } `json:"migrations"`
		}
		if json.Unmarshal([]byte(out[i:]), &doc) == nil {
			for _, m := range doc.Migrations {
				if m.Local != "" && m.Remote == "" {
					pending = append(pending, m.Local)
				}
			}
			return pending
		}
	}
	for _, line := range strings.Split(out, "\n") {
		cols := strings.Split(line, "|")
		if len(cols) < 3 {
			continue
		}
		local, remote := strings.TrimSpace(cols[0]), strings.TrimSpace(cols[1])
		if local != "" && remote == "" && strings.Trim(local, "0123456789") == "" {
			pending = append(pending, local)
		}
	}
	return pending
}

// --- {db:KEY} ----------------------------------------------------------------

var dbPlaceholder = regexp.MustCompile(`\{db(?::([A-Za-z0-9_-]*))?\}`)

// dbRefsIn are the {db:KEY} keys the given lines use. A command passes only the
// lines it is about to run: it needs the database for those and no others.
func dbRefsIn(texts []string) []string {
	seen := map[string]bool{}
	var refs []string
	for _, text := range texts {
		for _, m := range dbPlaceholder.FindAllStringSubmatch(text, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				refs = append(refs, m[1])
			}
		}
	}
	sort.Strings(refs)
	return refs
}

// runTexts are the lines `kitt up` and `kitt phone` run for an app: its dev line and its env.
func runTexts(apps ...App) []string {
	var texts []string
	for _, app := range apps {
		texts = append(texts, app.Dev)
		for _, v := range app.Env {
			texts = append(texts, v)
		}
	}
	return texts
}

// errDBDown is what a driver's env answers while the database is not up.
var errDBDown = errors.New("the database is not up")

// withDB fills {db:KEY} for the lines a command is about to run, from the
// driver's own env output (one call: it answers only while the database is up).
// It never falls back to another value; lines that use no {db:} leave the database alone.
func (c RepoConfig) withDB(lane Lane, texts []string) (RepoConfig, error) {
	refs := dbRefsIn(texts)
	if len(refs) == 0 {
		return c, nil
	}
	if c.DB == nil {
		return c, fail("kitt.toml uses {db:%s} but has no [db] section", refs[0])
	}
	if c.DBErr != nil {
		return c, c.DBErr
	}
	env, err := dbDriverFor(*c.DB, lane).env()
	if errors.Is(err, errDBDown) {
		return c, fail("kitt.toml uses {db:%s} and the database is not up: run `kitt db up`", refs[0])
	}
	if err != nil {
		return c, err
	}
	return c.fillDB(env, refs)
}

// fillDB sets the values for refs from env, or says which key the database does not give.
func (c RepoConfig) fillDB(env map[string]string, refs []string) (RepoConfig, error) {
	for _, ref := range refs {
		if ref == "" {
			return c, fail("{db} needs a key: {db:DB_URL}, {db:API_URL}, ... (kitt db status shows what the database gives)")
		}
		if _, ok := env[ref]; !ok {
			return c, fail("{db:%s} is not in the database's output; it gives: %s", ref, strings.Join(sortedKeys(env), ", "))
		}
	}
	c.dbVals = env
	return c, nil
}

// --- the effective environment of one app --------------------------------------

// EnvEntry is one variable an app ends up with and where it came from.
type EnvEntry struct {
	Key, Value string
	// Source is "lane" for what kitt.toml sets, else the file's path from the lane's root.
	Source string
	// Linked says the file is one of kitt.toml's `link` files: the main checkout's, shared by every lane.
	Linked bool
	// Host is the first database host the value points at, "" when it is not an address.
	Host string
	// Hosts are every host the value names; Problem says the value cannot be read.
	Hosts   []string
	Problem string
}

func newEnvEntry(key, value, source string, linked bool) EnvEntry {
	e := EnvEntry{Key: key, Value: value, Source: source, Linked: linked}
	if !dbKey.MatchString(key) && !dbSchemes[schemeOf(value)] {
		return e
	}
	addr := parseDBAddr(key, value)
	e.Hosts, e.Problem = addr.Hosts, addr.Problem
	if len(addr.Hosts) > 0 {
		e.Host = addr.Hosts[0]
	}
	return e
}

// effectiveEnv is what one app's environment holds in a lane: linked files the app's
// directory has, then its env_files, then the lane's own values ([app.env] with
// {db:KEY} filled from cfg, and port_env), each later source winning. Files come
// through read, so the function touches nothing.
func effectiveEnv(cfg RepoConfig, app App, lane Lane, read func(rel string) (string, bool)) []EnvEntry {
	entries := map[string]EnvEntry{}
	apply := func(rel string, linked bool) {
		content, ok := read(rel)
		if !ok {
			return
		}
		for key, value := range parseDBEnv(content) {
			entries[key] = newEnvEntry(key, value, rel, linked)
		}
	}
	dir := path.Clean(filepath.ToSlash(app.Dir))
	for _, link := range cfg.Link {
		link = path.Clean(filepath.ToSlash(link))
		if path.Dir(link) == dir {
			apply(link, true)
		}
	}
	linked := map[string]bool{}
	for _, link := range cfg.Link {
		linked[path.Clean(filepath.ToSlash(link))] = true
	}
	for _, name := range app.EnvFiles {
		rel := path.Join(dir, filepath.ToSlash(name))
		apply(rel, linked[rel])
	}
	for key, value := range laneEnv(cfg, app, lane) {
		entries[key] = newEnvEntry(key, value, "lane", false)
	}
	out := make([]EnvEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func isLoopback(host string) bool {
	switch host {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0", "host.docker.internal":
		return true
	}
	return false
}
