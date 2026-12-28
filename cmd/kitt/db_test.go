package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// No test may reach a real database CLI: unless a test installs a fake, asking for a driver is a bug.
func TestMain(m *testing.M) {
	runAsProgram()
	// Nor may a test pin the terminal it runs in.
	pinOwnTerminal = func() bool { return false }
	dbDriverFor = func(DBCfg, Lane) dbDriver {
		panic("a test asked for the real database driver: install a fake with useFake")
	}
	// Nor may one reach Linear: a request to its real host is a bug, a test server is fine.
	linearTransport = guardedTransport{http.DefaultTransport}
	os.Exit(m.Run())
}

type guardedTransport struct{ next http.RoundTripper }

func (g guardedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if host := r.URL.Hostname(); host != "127.0.0.1" && host != "localhost" && host != "::1" {
		panic("a test reached " + host + " through the Linear client: point linearEndpoint at an httptest server")
	}
	return g.next.RoundTrip(r)
}

func configFrom(t *testing.T, toml string) RepoConfig {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kitt.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return loadRepoConfig(dir, dir)
}

func TestDBConfigSupabaseDefaults(t *testing.T) {
	cfg := configFrom(t, "name = \"example-app\"\n[db]\nkind = \"supabase\"\nseed = [\"make seed\"]\ncheck = [\"make seeded\"]\n")
	if cfg.DBErr != nil || cfg.DB == nil {
		t.Fatalf("db %v err %v", cfg.DB, cfg.DBErr)
	}
	if cfg.DB.dir() != "." || !reflect.DeepEqual(cfg.DB.Seed, []string{"make seed"}) || !reflect.DeepEqual(cfg.DB.Check, []string{"make seeded"}) {
		t.Fatalf("parsed %+v", cfg.DB)
	}
	if len(cfg.DB.Local) != 0 {
		t.Fatalf("local defaults to nothing beyond loopback: %v", cfg.DB.Local)
	}
}

func TestDBConfigCommandKind(t *testing.T) {
	cfg := configFrom(t, `[db]
kind = "command"
dir = "infra"
up = "docker compose up -d db"
down = "docker compose stop db"
status = "docker compose exec db pg_isready"
env = "./print-env.sh"
local = ["box.dev.example.com"]

[db.hosted_env]
PGOPTIONS = "-c default_transaction_read_only=on"
`)
	if cfg.DBErr != nil {
		t.Fatal(cfg.DBErr)
	}
	if cfg.DB.Up != "docker compose up -d db" || cfg.DB.Env != "./print-env.sh" || cfg.DB.dir() != "infra" {
		t.Fatalf("parsed %+v", cfg.DB)
	}
	if !reflect.DeepEqual(cfg.DB.Local, []string{"box.dev.example.com"}) || cfg.DB.HostedEnv["PGOPTIONS"] != "-c default_transaction_read_only=on" {
		t.Fatalf("local %v hosted_env %v", cfg.DB.Local, cfg.DB.HostedEnv)
	}
}

func TestDBConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct{ toml, want string }{
		"unknown key":          {"[db]\nkind = \"supabase\"\nsedd = [\"x\"]\n", "sedd"},
		"missing up":           {"[db]\nkind = \"command\"\ndown = \"d\"\nstatus = \"s\"\n", "needs `up`"},
		"missing status":       {"[db]\nkind = \"command\"\nup = \"u\"\ndown = \"d\"\n", "needs `status`"},
		"supabase with up":     {"[db]\nkind = \"supabase\"\nup = \"u\"\n", "only for kind = \"command\""},
		"unknown kind":         {"[db]\nkind = \"mongo\"\n", "not known"},
		"no kind":              {"[db]\nseed = [\"x\"]\n", "needs kind"},
		"bad local pattern":    {"[db]\nkind = \"supabase\"\nlocal = [\"[\"]\n", "no wildcard"},
		"old hosted key":       {"[db]\nkind = \"supabase\"\nhosted = [\"*.x.co\"]\n", "hosted"},
		"unknown key, command": {"[db]\nkind = \"command\"\nup = \"u\"\ndown = \"d\"\nstatus = \"s\"\nrestart = \"r\"\n", "restart"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := configFrom(t, tc.toml)
			if cfg.DBErr == nil || !strings.Contains(cfg.DBErr.Error(), tc.want) {
				t.Fatalf("err %v, want it to say %q", cfg.DBErr, tc.want)
			}
		})
	}
}

func TestDBConfigAbsent(t *testing.T) {
	cfg := configFrom(t, "name = \"example-app\"\n")
	if cfg.DB != nil || cfg.DBErr != nil {
		t.Fatalf("no [db] is no error: %v %v", cfg.DB, cfg.DBErr)
	}
	if err := cfg.dbReady(); err == nil || !strings.Contains(err.Error(), "no [db] section") {
		t.Fatalf("dbReady: %v", err)
	}
}

// fakeDB records what kitt asks of a database and answers from its fields.
type fakeDB struct {
	calls   []string
	upNow   bool
	values  map[string]string
	pend    []string
	pendOK  bool
	pendErr error
	envErr  error
	// log, when set, also takes every call, so a test can order them against other events.
	log      *[]string
	noReset  bool
	resetErr error
	dumpErr  error
	dumpBody string
}

func (f *fakeDB) rec(call string) {
	f.calls = append(f.calls, call)
	if f.log != nil {
		*f.log = append(*f.log, "db:"+call)
	}
}

func (f *fakeDB) canReset() bool { return !f.noReset }
func (f *fakeDB) reset() error   { f.rec("reset"); return f.resetErr }
func (f *fakeDB) migrateUp() error {
	f.rec("migrateUp")
	return nil
}
func (f *fakeDB) dump(path string) error {
	f.rec("dump")
	if f.dumpErr != nil {
		return f.dumpErr
	}
	body := f.dumpBody
	if body == "" {
		body = "COPY x;\n"
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

func (f *fakeDB) up() error   { f.rec("up"); f.upNow = true; return nil }
func (f *fakeDB) down() error { f.rec("down"); f.upNow = false; return nil }
func (f *fakeDB) isUp() bool  { f.calls = append(f.calls, "isUp"); return f.upNow }
func (f *fakeDB) env() (map[string]string, error) {
	f.calls = append(f.calls, "env")
	if !f.upNow {
		return nil, errDBDown
	}
	return f.values, f.envErr
}
func (f *fakeDB) pending() ([]string, bool, error) {
	f.calls = append(f.calls, "pending")
	return f.pend, f.pendOK, f.pendErr
}

func useFake(t *testing.T, f *fakeDB) {
	t.Helper()
	old := dbDriverFor
	dbDriverFor = func(DBCfg, Lane) dbDriver { return f }
	t.Cleanup(func() { dbDriverFor = old })
}

func dbRepo() (RepoConfig, Lane) {
	cfg := RepoConfig{
		DB: &DBCfg{Kind: dbSupabase},
		Apps: []App{
			{Name: "api", Port: 8000, Env: map[string]string{"DATABASE_URL": "{db:DB_URL}", "SELF": "http://localhost:{port}"}},
			{Name: "web", Port: 3000, Env: map[string]string{"X": "plain"}},
		},
	}
	return cfg, Lane{Name: "one", Slot: 1, Path: "/lane", Main: "/main"}
}

func TestDBPlaceholderFillsFromDriverOutput(t *testing.T) {
	f := &fakeDB{upNow: true, values: map[string]string{"DB_URL": "postgresql://postgres:pw@127.0.0.1:54322/postgres", "API_URL": "http://127.0.0.1:54321"}}
	useFake(t, f)
	cfg, lane := dbRepo()
	cfg.Apps[1].Env["Y"] = "{db:API_URL}"
	cfg, err := cfg.withDB(lane, runTexts(cfg.Apps...))
	if err != nil {
		t.Fatal(err)
	}
	api := laneEnv(cfg, cfg.Apps[0], lane)
	if api["DATABASE_URL"] != "postgresql://postgres:pw@127.0.0.1:54322/postgres" || api["SELF"] != "http://localhost:8010" {
		t.Fatalf("api env %v", api)
	}
	if got := laneEnv(cfg, cfg.Apps[1], lane)["Y"]; got != "http://127.0.0.1:54321" {
		t.Fatalf("web Y = %q", got)
	}
	if got := cfg.expand("psql {db:DB_URL}", App{}, lane); !strings.HasPrefix(got, "psql postgresql://") {
		t.Fatalf("expand in a line: %q", got)
	}
}

func TestDBPlaceholderFailsWhileDown(t *testing.T) {
	f := &fakeDB{upNow: false, values: map[string]string{"DB_URL": "should never be used"}}
	useFake(t, f)
	cfg, lane := dbRepo()
	got, err := cfg.withDB(lane, runTexts(cfg.Apps[:1]...))
	if err == nil || !strings.Contains(err.Error(), "kitt db up") {
		t.Fatalf("err %v, want it to say to run kitt db up", err)
	}
	if got.dbVals != nil {
		t.Fatal("no value may fill in while the database is down")
	}
	if len(f.calls) != 1 || f.calls[0] != "env" {
		t.Fatalf("one driver call says it is down: %v", f.calls)
	}
}

func TestDBPlaceholderOnlyForAppsRun(t *testing.T) {
	f := &fakeDB{upNow: false}
	useFake(t, f)
	cfg, lane := dbRepo()
	if _, err := cfg.withDB(lane, runTexts(cfg.Apps[1:]...)); err != nil {
		t.Fatalf("web has no {db:}: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("the driver was asked %v for an app that needs nothing from it", f.calls)
	}
}

func TestDBPlaceholderUnknownKeyNamesWhatExists(t *testing.T) {
	useFake(t, &fakeDB{upNow: true, values: map[string]string{"API_URL": "a", "ANON_KEY": "k"}})
	cfg, lane := dbRepo()
	_, err := cfg.withDB(lane, runTexts(cfg.Apps...))
	if err == nil || !strings.Contains(err.Error(), "{db:DB_URL}") || !strings.Contains(err.Error(), "ANON_KEY, API_URL") {
		t.Fatalf("err %v", err)
	}
}

func TestDBPlaceholderWithoutSectionOrWithBadSection(t *testing.T) {
	cfg, lane := dbRepo()
	cfg.DB = nil
	if _, err := cfg.withDB(lane, runTexts(cfg.Apps...)); err == nil || !strings.Contains(err.Error(), "no [db] section") {
		t.Fatalf("err %v", err)
	}
	cfg, _ = dbRepo()
	cfg.DBErr = errors.New("[db] needs kind")
	if _, err := cfg.withDB(lane, runTexts(cfg.Apps...)); err == nil || !strings.Contains(err.Error(), "needs kind") {
		t.Fatalf("err %v", err)
	}
}

func TestDBPlaceholderInChecksAndRepoLines(t *testing.T) {
	useFake(t, &fakeDB{upNow: true, values: map[string]string{"DB_URL": "pg://x"}})
	cfg, lane := dbRepo()
	cfg.Apps = []App{{Name: "api", Checks: []string{"test --db {db:DB_URL}"}}}
	cfg.Checks = []string{"lint {db:DB_URL}"}
	got, err := cfg.withDB(lane, append(append([]string{}, cfg.Apps[0].Checks...), cfg.Checks...))
	if err != nil {
		t.Fatal(err)
	}
	if got.expand(cfg.Apps[0].Checks[0], cfg.Apps[0], lane) != "test --db pg://x" || got.expand(cfg.Checks[0], App{}, lane) != "lint pg://x" {
		t.Fatal("checks do not get {db:KEY}")
	}
}

func TestEffectiveEnvLaneBeatsLinkedFile(t *testing.T) {
	files := map[string]string{
		"apps/api/.env.local":    "DATABASE_URL=postgresql://u:p@db.abcdefgh.supabase.co:5432/postgres\nPLAIN=1\nSTRIPE_KEY=sk\n",
		"apps/api/.env.extra":    "EXTRA_DB_HOST=pg.internal.example.com\nPLAIN=2\n",
		"elsewhere/.env.ignored": "DATABASE_URL=nope\n",
	}
	read := func(rel string) (string, bool) { c, ok := files[rel]; return c, ok }
	cfg := RepoConfig{
		Link: []string{"apps/api/.env.local", "elsewhere/.env.ignored"},
		Apps: []App{{Name: "api", Dir: "apps/api", EnvFiles: []string{".env.extra"}, PortEnv: "PORT", Port: 8000,
			Env: map[string]string{"DATABASE_URL": "{db:DB_URL}"}}},
	}
	cfg.dbVals = map[string]string{"DB_URL": "postgresql://postgres:postgres@127.0.0.1:54322/postgres"}
	entries := map[string]EnvEntry{}
	for _, e := range effectiveEnv(cfg, cfg.Apps[0], Lane{Slot: 2}, read) {
		entries[e.Key] = e
	}

	db := entries["DATABASE_URL"]
	if db.Source != "lane" || db.Host != "127.0.0.1" || db.Linked {
		t.Fatalf("the lane's value wins over the linked file: %+v", db)
	}
	if e := entries["PLAIN"]; e.Value != "2" || e.Source != "apps/api/.env.extra" || e.Linked {
		t.Fatalf("env_files come after linked files: %+v", e)
	}
	if e := entries["STRIPE_KEY"]; e.Source != "apps/api/.env.local" || !e.Linked || e.Host != "" {
		t.Fatalf("a linked file's own value: %+v", e)
	}
	if e := entries["EXTRA_DB_HOST"]; e.Host != "pg.internal.example.com" {
		t.Fatalf("a bare host: %+v", e)
	}
	if e := entries["PORT"]; e.Value != "8020" || e.Source != "lane" {
		t.Fatalf("port_env: %+v", e)
	}
	if _, ok := entries["DATABASE_URL"]; !ok || len(entries) != 5 {
		t.Fatalf("a file outside the app's directory is not its env: %v", entries)
	}
}

func TestEffectiveEnvLinkedFileWinsWhenLaneSetsNothing(t *testing.T) {
	read := func(rel string) (string, bool) {
		return "SUPABASE_URL=https://abcdefgh.supabase.co\n", rel == "apps/m/.env.local"
	}
	cfg := RepoConfig{Link: []string{"apps/m/.env.local"}, Apps: []App{{Name: "m", Dir: "apps/m"}}}
	got := effectiveEnv(cfg, cfg.Apps[0], Lane{}, read)
	if len(got) != 1 || got[0].Host != "abcdefgh.supabase.co" || !got[0].Linked || got[0].Source != "apps/m/.env.local" {
		t.Fatalf("%+v", got)
	}
}

func fixedRun(failOn string, ran *[]string) func(dir, line string) error {
	return func(dir, line string) error {
		*ran = append(*ran, dir+" $ "+line)
		if failOn != "" && strings.Contains(line, failOn) {
			return errors.New("exit 1")
		}
		return nil
	}
}

func TestDBUpDownCallTheDriver(t *testing.T) {
	f := &fakeDB{}
	cfg, lane := dbRepo()
	if out, err := runDB("up", cfg, lane, f, nil, false); err != nil || out[0] != "database  up" {
		t.Fatalf("%v %v", out, err)
	}
	if out, _ := runDB("up", cfg, lane, f, nil, false); out[0] != "database  already up" {
		t.Fatalf("up twice: %v", out)
	}
	if _, err := runDB("down", cfg, lane, f, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, ","); got != "isUp,up,isUp,down" {
		t.Fatalf("calls %s", got)
	}
}

func TestDBSeedRunsLinesFromLaneRoot(t *testing.T) {
	f := &fakeDB{upNow: true, values: map[string]string{"DB_URL": "postgresql://postgres:pw@127.0.0.1:54322/postgres"}}
	useFake(t, f)
	cfg, lane := dbRepo()
	cfg.DB.Seed = []string{"make seed", "load {db:DB_URL} {lane}"}
	var ran []string
	if _, err := runDB("seed", cfg, lane, f, fixedRun("", &ran), false); err != nil {
		t.Fatal(err)
	}
	want := []string{"/lane $ make seed", "/lane $ load postgresql://postgres:pw@127.0.0.1:54322/postgres one"}
	if !reflect.DeepEqual(ran, want) {
		t.Fatalf("ran %v want %v", ran, want)
	}
}

func TestDBSeedRefusesWhileDownAndStopsOnFailure(t *testing.T) {
	cfg, lane := dbRepo()
	cfg.DB.Seed = []string{"one", "two", "three"}
	var ran []string
	if _, err := runDB("seed", cfg, lane, &fakeDB{upNow: false}, fixedRun("", &ran), false); err == nil || !strings.Contains(err.Error(), "kitt db up") || len(ran) != 0 {
		t.Fatalf("down: %v ran %v", err, ran)
	}
	_, err := runDB("seed", cfg, lane, &fakeDB{upNow: true, values: map[string]string{"DB_URL": localDBURL}}, fixedRun("two", &ran), false)
	if err == nil || !strings.Contains(err.Error(), "two") || len(ran) != 2 {
		t.Fatalf("failure: %v ran %v", err, ran)
	}
	cfg.DB.Seed = nil
	if _, err := runDB("seed", cfg, lane, &fakeDB{upNow: true}, nil, false); err == nil || !strings.Contains(err.Error(), "no `seed`") {
		t.Fatalf("no seed lines: %v", err)
	}
}

func TestDBStatusLocal(t *testing.T) {
	f := &fakeDB{upNow: true, pendOK: true, pend: []string{"20261126060000", "20261126070000"},
		values: map[string]string{"DB_URL": "postgresql://postgres:secret@127.0.0.1:54322/postgres", "API_URL": "http://127.0.0.1:54321"}}
	useFake(t, f)
	cfg, lane := dbRepo()
	cfg.DB.Check = []string{"check-seed"}
	var ran []string
	got := dbStatusLines(cfg, lane, f, fixedRun("", &ran))
	want := []string{
		"kind      supabase",
		"target    local  127.0.0.1 (local)",
		"up        yes",
		"pending   2: 20261126060000, 20261126070000",
		"seed      present",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(strings.Join(got, "\n"), "secret") {
		t.Fatal("status must not print a password")
	}
	if !reflect.DeepEqual(ran, []string{"/lane $ check-seed"}) {
		t.Fatalf("check ran %v", ran)
	}
}

func TestDBStatusHostedTargetWithProjectRef(t *testing.T) {
	f := &fakeDB{upNow: true, pendOK: true, values: map[string]string{"DB_URL": "postgresql://postgres.abcdefgh:pw@aws-0-eu.pooler.supabase.com:5432/postgres"}}
	cfg, lane := dbRepo()
	got := dbStatusLines(cfg, lane, f, nil)
	if got[1] != "target    hosted  aws-0-eu.pooler.supabase.com (project abcdefgh)" || got[3] != "pending   none" || got[4] != "seed      no `check` line in [db]" {
		t.Fatalf("%v", got)
	}
}

func TestDBStatusMissingSeedAndDown(t *testing.T) {
	f := &fakeDB{upNow: true, pendOK: false, values: map[string]string{"API_URL": "http://localhost:54321"}}
	cfg, lane := dbRepo()
	cfg.DB.Check = []string{"check-seed"}
	var ran []string
	got := dbStatusLines(cfg, lane, f, fixedRun("check", &ran))
	if got[3] != "pending   not reported by this driver" || !strings.HasPrefix(got[4], "seed      missing: check-seed") {
		t.Fatalf("%v", got)
	}
	down := dbStatusLines(cfg, lane, &fakeDB{}, nil)
	if down[2] != "up        no" || len(down) != 5 {
		t.Fatalf("down: %v", down)
	}
}

func TestParseMigrationList(t *testing.T) {
	json := `Connecting to local database...
{"migrations":[{"local":"1","remote":"1","time":"t"},{"local":"2","remote":"","time":"t"},{"local":"","remote":"3","time":"t"}],"message":"Migrations listed"}`
	if got := parseMigrationList(json); !reflect.DeepEqual(got, []string{"2"}) {
		t.Fatalf("json: %v", got)
	}
	table := "   Local            | Remote           | Time (UTC)            \n  ------------------|------------------|-----------------------\n   20261125120000   | 20261125120000   | 2026-11-25 12:00:00   \n   20261126060000   |                  | 2026-11-26 06:00:00   \n                    | 20261124120000   | 2026-11-24 12:00:00   \n"
	if got := parseMigrationList(table); !reflect.DeepEqual(got, []string{"20261126060000"}) {
		t.Fatalf("table: %v", got)
	}
}

func TestParseDBEnvSkipsNoise(t *testing.T) {
	got := parseDBEnv("Stopped services: [a b]\nAPI_URL=\"http://127.0.0.1:54321\"\nexport KEY=v\n\nnot a line\n")
	if !reflect.DeepEqual(got, map[string]string{"API_URL": "http://127.0.0.1:54321", "KEY": "v"}) {
		t.Fatalf("%v", got)
	}
}

func TestCommandDriverRunsTheReposLines(t *testing.T) {
	dir := t.TempDir()
	d := commandDriver{dir: dir, cfg: DBCfg{Kind: dbCommand, Up: line("write", "up.marker", ""), Down: line("remove", "up.marker"), Status: line("need", "up.marker"), Env: line("print", "DB_URL=postgres://localhost/x", "print", "noise")}}
	if d.isUp() {
		t.Fatal("up before up")
	}
	if err := d.up(); err != nil || !d.isUp() {
		t.Fatalf("up: %v", err)
	}
	env, err := d.env()
	if err != nil || env["DB_URL"] != "postgres://localhost/x" || len(env) != 1 {
		t.Fatalf("env %v %v", env, err)
	}
	if _, known, _ := d.pending(); known {
		t.Fatal("a command driver cannot say what is pending")
	}
	if err := d.down(); err != nil || d.isUp() {
		t.Fatalf("down: %v", err)
	}
	if _, err := (commandDriver{dir: dir}).env(); err == nil || !strings.Contains(err.Error(), "no `env` line") {
		t.Fatalf("env without a line: %v", err)
	}
}

func TestUpNeedsTheDatabaseForDBPlaceholders(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	port := strconv.Itoa(unusedPort(t))
	toml := "name = \"example-app\"\n[db]\nkind = \"supabase\"\n[[app]]\nname = \"api\"\nkind = \"backend\"\ndir = \".\"\nport = " + port + "\ndev = \"serve {port}\"\n[app.env]\nDATABASE_URL = \"{db:DB_URL}\"\n"
	if err := os.WriteFile(filepath.Join(dir, "kitt.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	lane := Lane{Name: "one", Path: dir, Main: dir, Managed: true, IsMain: true}

	f := &fakeDB{upNow: false}
	useFake(t, f)
	if _, _, err := upApps(lane, []string{"api"}, true, false, false); err == nil || !strings.Contains(err.Error(), "kitt db up") {
		t.Fatalf("down: %v", err)
	}

	f.upNow, f.values = true, map[string]string{"DB_URL": "postgresql://postgres:pw@127.0.0.1:54322/postgres"}
	lines, _, err := upApps(lane, []string{"api"}, true, false, false)
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "serve "+port) {
		t.Fatalf("up: %v %v", lines, err)
	}
}
