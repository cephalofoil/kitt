package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const localDBURL = "postgresql://postgres:pw@127.0.0.1:54322/postgres"

func localFake() *fakeDB {
	return &fakeDB{upNow: true, pendOK: true, values: map[string]string{"DB_URL": localDBURL, "API_URL": "http://127.0.0.1:54321"}}
}

// mutating are the calls that change the database; reads (isUp, env, pending) are not counted.
func mutating(calls []string) []string {
	var out []string
	for _, c := range calls {
		switch c {
		case "up", "down", "reset", "migrateUp", "dump":
			out = append(out, c)
		}
	}
	return out
}

func dbCfg(db DBCfg, mode string) RepoConfig {
	return RepoConfig{Name: "r", DB: &db, Stack: StackCfg{Mode: mode}}
}

func TestResetDumpsFirstThenResetsThenSeedsOnlyTheFirstTime(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := localFake()
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Seed: []string{"seed-one"}}, "")
	lane := Lane{Repo: "r", Name: "a", Path: "/lanes/a", Main: "/repo/r"}
	var order []string
	f.log = &order
	run := func(dir, line string) error { order = append(order, "seed:"+line); return nil }

	lines, err := runDB("reset", cfg, lane, f, run, false)
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, o := range order {
		if o != "db:isUp" && o != "db:env" {
			calls = append(calls, o)
		}
	}
	if !reflect.DeepEqual(calls, []string{"db:dump", "db:reset", "seed:seed-one"}) {
		t.Fatalf("order %v", calls)
	}
	path := loadState().DBDump["r"]
	if path == "" || !strings.Contains(strings.Join(lines, "\n"), path) {
		t.Fatalf("the dump path is recorded (%q) and printed:\n%s", path, strings.Join(lines, "\n"))
	}

	order = nil
	if _, err := runDB("reset", cfg, lane, f, run, false); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); strings.Count(strings.Join(got, ","), "dump") != 1 {
		t.Fatalf("only the first reset dumps: %v", got)
	}
}

func TestDumpIsOutsideTheRepoAndPrivate(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	repo := t.TempDir()
	cfg := dbCfg(DBCfg{Kind: dbSupabase}, "")
	lane := Lane{Repo: "r", Name: "a", Path: repo, Main: repo}
	if _, err := runDB("reset", cfg, lane, localFake(), nil, false); err != nil {
		t.Fatal(err)
	}
	path := loadState().DBDump["r"]
	if within(path, repo) || !within(path, configDir()) || !strings.HasSuffix(path, ".sql") || !strings.Contains(path, "db-dumps") {
		t.Fatalf("dump at %s", path)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("mode: %v %v", info, err)
	}
}

func TestSnapshotFalseSkipsTheDump(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	off := false
	f := localFake()
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Snapshot: &off}, "")
	if _, err := runDB("reset", cfg, Lane{Repo: "r", Name: "a"}, f, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"reset"}) {
		t.Fatalf("%v", got)
	}
}

func TestFailedDumpAbortsTheReset(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := localFake()
	f.dumpErr = errors.New("pg_dump: boom")
	cfg := dbCfg(DBCfg{Kind: dbSupabase}, "")
	_, err := runDB("reset", cfg, Lane{Repo: "r", Name: "a"}, f, nil, false)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err %v", err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"dump"}) {
		t.Fatalf("nothing is reset after a failed dump: %v", got)
	}
	if loadState().DBDump["r"] != "" {
		t.Fatal("a failed dump is not recorded")
	}
}

func TestUseAndResetBothRecordTheOwner(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	cfg := dbCfg(DBCfg{Kind: dbSupabase}, "")
	a := Lane{Repo: "r", Name: "a", Path: "/lanes/a"}
	if _, err := runDB("reset", cfg, a, localFake(), nil, false); err != nil {
		t.Fatal(err)
	}
	if owner := loadState().DBOwner["r"]; owner.Lane != a.key() {
		t.Fatalf("reset records the lane whose migrations it applied: %+v", owner)
	}
	if _, err := runDB("use", cfg, a, localFake(), nil, false); err != nil {
		t.Fatal(err)
	}
	if owner := loadState().DBOwner["r"]; owner.Name != "a" || owner.Lane != a.key() {
		t.Fatalf("owner %+v", owner)
	}
	status := strings.Join(dbStatusLines(cfg, a, localFake(), nil), "\n")
	if !strings.Contains(status, "owner     a") || !strings.Contains(status, "dump      ") {
		t.Fatalf("status shows owner and dump:\n%s", status)
	}
}

func TestResetAndUseRefuseANonLocalTargetEvenWithHosted(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := localFake()
	f.values = map[string]string{"DB_URL": "postgresql://postgres.abcdefgh:pw@aws-0-eu.pooler.supabase.com:5432/postgres"}
	cfg := dbCfg(DBCfg{Kind: dbSupabase}, "")
	for _, sub := range []string{"reset", "use"} {
		_, err := runDB(sub, cfg, Lane{Repo: "r", Name: "a"}, f, nil, true)
		if err == nil || !strings.Contains(err.Error(), "not local") || !strings.Contains(err.Error(), "project abcdefgh") {
			t.Fatalf("%s: %v", sub, err)
		}
	}
	if got := mutating(f.calls); len(got) != 0 {
		t.Fatalf("a hosted target is never dumped or reset: %v", got)
	}
}

func TestCommandKindWithoutResetLineDoesNothingDestructive(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := localFake()
	f.noReset = true
	useFake(t, f)
	cfg := dbCfg(DBCfg{Kind: dbCommand, Up: "u", Down: "d", Status: "s"}, "single")
	lane := Lane{Repo: "r", Name: "a"}
	for _, sub := range []string{"reset", "use"} {
		if _, err := runDB(sub, cfg, lane, f, nil, false); !errors.Is(err, errNoReset) {
			t.Fatalf("%s: %v", sub, err)
		}
	}
	lines, err := followDB(lane, cfg, dbFollow, nil)
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "no `reset` line") {
		t.Fatalf("follow: %v %v", lines, err)
	}
	if got := mutating(f.calls); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestCommandDriverResetAndDumpLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	dir := t.TempDir()
	d := commandDriver{dir: dir, cfg: DBCfg{Kind: dbCommand, Reset: "touch was-reset", Dump: "echo data > {dump}"}}
	if !d.canReset() || (commandDriver{}).canReset() {
		t.Fatal("canReset follows the reset line")
	}
	if err := d.reset(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "was-reset")); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "x.sql")
	if err := d.dump(out); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(out); strings.TrimSpace(string(data)) != "data" {
		t.Fatalf("dump wrote %q", data)
	}
}

func TestDBConfigFollowSnapshotResetDump(t *testing.T) {
	cfg := configFrom(t, "[db]\nkind = \"command\"\nup = \"u\"\ndown = \"d\"\nstatus = \"s\"\nreset = \"r\"\ndump = \"pg_dump -f {dump}\"\nfollow = \"manual\"\nsnapshot = false\n")
	if cfg.DBErr != nil || cfg.DB.Reset != "r" || cfg.DB.Follow != "manual" || cfg.DB.snapshot() {
		t.Fatalf("%+v %v", cfg.DB, cfg.DBErr)
	}
	for name, toml := range map[string]string{
		"dump without {dump}": "[db]\nkind = \"command\"\nup = \"u\"\ndown = \"d\"\nstatus = \"s\"\ndump = \"pg_dump\"\n",
		"unknown follow":      "[db]\nkind = \"supabase\"\nfollow = \"always\"\n",
		"supabase reset":      "[db]\nkind = \"supabase\"\nreset = \"x\"\n",
	} {
		if c := configFrom(t, toml); c.DBErr == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if (DBCfg{}).followMode(StackCfg{Mode: "single"}) != "stack" || (DBCfg{}).followMode(StackCfg{}) != "manual" || (DBCfg{Follow: "manual"}).followMode(StackCfg{Mode: "single"}) != "manual" {
		t.Fatal("follow defaults to stack in single mode, manual in parallel")
	}
}

// --- follow the stack -------------------------------------------------------------

func followWorld(t *testing.T, db DBCfg, mode string) (*stackWorld, *fakeDB, *[]string) {
	t.Helper()
	w := newStackWorld(t, mode)
	w.cfg.DB = &db
	f := localFake()
	var log []string
	f.log = &log
	useFake(t, f)
	stopper = func(lane Lane, cfg RepoConfig) []string {
		log = append(log, "stop:"+lane.Name)
		return nil
	}
	return w, f, &log
}

func TestFollowSwitchesTheDatabaseToTheNewLaneAfterTheOldOnesStop(t *testing.T) {
	w, f, log := followWorld(t, DBCfg{Kind: dbSupabase}, "single")
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if owner := loadState().DBOwner["r"]; owner.Name != "a" {
		t.Fatalf("first lane to take the stack owns the database: %+v", owner)
	}
	*log, f.calls = nil, nil
	if _, err := w.acquire("b", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	var seq []string
	for _, e := range *log {
		if e == "stop:a" || e == "db:reset" || e == "db:dump" {
			seq = append(seq, e)
		}
	}
	if !reflect.DeepEqual(seq, []string{"stop:a", "db:reset"}) {
		t.Fatalf("use for b comes after a's stop: %v (all %v)", seq, *log)
	}
	if owner := loadState().DBOwner["r"]; owner.Name != "b" {
		t.Fatalf("owner %+v", owner)
	}
}

func TestFollowStartsADownDatabaseBeforeUse(t *testing.T) {
	w, f, _ := followWorld(t, DBCfg{Kind: dbSupabase}, "single")
	f.upNow = false
	f.values = map[string]string{"DB_URL": localDBURL}
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"up", "dump", "reset"}) {
		t.Fatalf("%v", got)
	}
}

func TestFollowSameLanePendingMigrationsMigrateUpOnly(t *testing.T) {
	w, f, _ := followWorld(t, DBCfg{Kind: dbSupabase}, "single")
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	f.pend = []string{"20261130000000"}
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"migrateUp"}) {
		t.Fatalf("pending migrations are applied, nothing is wiped: %v", got)
	}
}

func TestFollowSameLaneNothingPendingDoesNothing(t *testing.T) {
	w, f, _ := followWorld(t, DBCfg{Kind: dbSupabase}, "single")
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestFollowManualAndParallelDoNothing(t *testing.T) {
	w, f, _ := followWorld(t, DBCfg{Kind: dbSupabase, Follow: "manual"}, "single")
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("manual: %v", f.calls)
	}
	w2, f2, _ := followWorld(t, DBCfg{Kind: dbSupabase}, "")
	if _, err := w2.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if len(f2.calls) != 0 {
		t.Fatalf("parallel: %v", f2.calls)
	}
}

func TestClaimResetForcesAResetForTheOwnerToo(t *testing.T) {
	w, f, _ := followWorld(t, DBCfg{Kind: dbSupabase}, "single")
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if _, _, err := acquireStack(w.lane("a"), w.cfg, "hard", "claim", 0, false, dbForceReset); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"reset"}) {
		t.Fatalf("claim --reset: %v", got)
	}
	// Even under follow = manual.
	manual := dbCfg(DBCfg{Kind: dbSupabase, Follow: "manual"}, "single")
	f.calls = nil
	if _, err := followDB(w.lane("a"), manual, dbForceReset, nil); err != nil || len(mutating(f.calls)) != 1 {
		t.Fatalf("manual + --reset: %v %v", err, f.calls)
	}
}

func TestFailedResetAbortsTheStartAndStartsNoApp(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := localFake()
	f.resetErr = errors.New("migration 3 failed")
	useFake(t, f)
	dir := t.TempDir()
	toml := "[stack]\nmode = \"single\"\n[db]\nkind = \"supabase\"\n[[app]]\nname = \"api\"\nkind = \"backend\"\ndir = \".\"\nport = 8000\ndev = \"serve\"\n"
	if err := os.WriteFile(filepath.Join(dir, "kitt.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	// A herdr that does nothing: the single mode asks for one, no pane is ever opened.
	oldPicked, oldUsing := herdrPicked, herdrUsing
	herdrPicked, herdrUsing = true, tuiBackend{}
	t.Cleanup(func() { herdrPicked, herdrUsing = oldPicked, oldUsing })
	t.Setenv("PATH", "")
	lane := Lane{Repo: "r", Name: "one", Path: dir, Main: dir, Managed: true, IsMain: true}
	_, _, err := upApps(lane, []string{"api"}, false, false, false)
	if err == nil || !strings.Contains(err.Error(), "migration 3 failed") {
		t.Fatalf("err %v", err)
	}
	if st := loadState().Lanes[lane.key()]; st != nil && len(st.Dev) != 0 {
		t.Fatalf("an app was started against a half-reset database: %+v", st.Dev)
	}
}

// --- proof begin -------------------------------------------------------------------

func TestProofBeginResetsThisLaneUnlessKeepDB(t *testing.T) {
	lane := guardRepo(t, "[db]\nkind = \"supabase\"\nseed = [\"true\"]\n", "PLAIN=1\n")
	f := localFake()
	useFake(t, f)
	if err := proofBegin(lane, map[string]string{"no-emulator": "true"}); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"dump", "reset"}) {
		t.Fatalf("proof begin: %v", got)
	}
	if owner := loadState().DBOwner[lane.Repo]; owner.Lane != lane.key() {
		t.Fatalf("owner %+v", owner)
	}
	f.calls = nil
	if err := proofBegin(lane, map[string]string{"no-emulator": "true"}); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"reset"}) {
		t.Fatalf("a proof always resets, the dump is only the first: %v", got)
	}
	f.calls = nil
	if err := proofBegin(lane, map[string]string{"no-emulator": "true", "keep-db": "true"}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("--keep-db leaves the database alone: %v", f.calls)
	}
}

func TestProofBeginAbortsOnAFailedReset(t *testing.T) {
	lane := guardRepo(t, "[db]\nkind = \"supabase\"\n", "PLAIN=1\n")
	f := localFake()
	f.resetErr = errors.New("seed.sql line 3")
	useFake(t, f)
	if err := proofBegin(lane, map[string]string{"no-emulator": "true"}); err == nil || !strings.Contains(err.Error(), "seed.sql line 3") {
		t.Fatalf("%v", err)
	}
	if st := loadState().Lanes[lane.key()]; st != nil && st.Proof != nil {
		t.Fatal("no proof starts on a half-reset database")
	}
}

// A manual reset in B leaves B's schema in the database: A must not be taken for its owner.
func TestResetInAnotherLaneMakesTheNextStartResetForTheOldOwner(t *testing.T) {
	w, f, _ := followWorld(t, DBCfg{Kind: dbSupabase}, "single")
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if _, err := runDB("reset", w.cfg, w.lane("b"), f, nil, false); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if _, err := w.acquire("a", "soft", 0, false); err != nil {
		t.Fatal(err)
	}
	if got := mutating(f.calls); !reflect.DeepEqual(got, []string{"reset"}) {
		t.Fatalf("a takes the stack after b's reset: want a reset for a, got %v", got)
	}
}
