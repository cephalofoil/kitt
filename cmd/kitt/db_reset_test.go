package main

import (
	"errors"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeSupabase stands in for the Supabase CLI and for the repo's reset line: it records
// every call and answers `status` with the given env text.
type fakeSupabase struct {
	calls    []string
	statusEv string
	failOn   string
	failWith string
}

func (f *fakeSupabase) install(t *testing.T) {
	t.Helper()
	oldCLI, oldFor := supabaseCLI, dbDriverFor
	supabaseCLI = func(dir string, _ time.Duration, name string, args ...string) (string, error) {
		call := strings.Join(args, " ")
		f.calls = append(f.calls, "cli:"+call)
		switch {
		case call == "status -o env":
			return f.statusEv, nil
		case args[0] == "db" && args[1] == "dump":
			return "", os.WriteFile(args[len(args)-1], []byte("COPY x;\n"), 0o644)
		case f.failOn != "" && strings.Contains(call, f.failOn):
			return "", errors.New(f.failWith)
		}
		return "", nil
	}
	dbDriverFor = newDBDriver
	t.Cleanup(func() { supabaseCLI, dbDriverFor = oldCLI, oldFor })
}

func (f *fakeSupabase) resets() []string {
	var out []string
	for _, c := range f.calls {
		if strings.Contains(c, "reset") {
			out = append(out, c)
		}
	}
	return out
}

const localStatus = "API_URL=\"http://127.0.0.1:54321\"\nDB_URL=\"postgresql://postgres:pw-secret-1@127.0.0.1:54322/postgres\"\n"

func resetLaneRepo(t *testing.T, reset string) (RepoConfig, Lane) {
	t.Helper()
	t.Setenv("KITT_HOME", t.TempDir())
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Reset: reset, Seed: []string{"seed-one"}}, "single")
	return cfg, Lane{Repo: "r", Name: "a", Path: t.TempDir(), Main: "/repo/r"}
}

func TestDBConfigSupabaseAcceptsAResetLine(t *testing.T) {
	cfg := configFrom(t, "[db]\nkind = \"supabase\"\nreset = \"bash scripts/reset.sh\"\n")
	if cfg.DBErr != nil || cfg.DB == nil || cfg.DB.Reset != "bash scripts/reset.sh" {
		t.Fatalf("db %+v err %v", cfg.DB, cfg.DBErr)
	}
	for _, key := range []string{"up", "down", "status", "env", "dump"} {
		cfg := configFrom(t, "[db]\nkind = \"supabase\"\n"+key+" = \"x {dump}\"\n")
		if cfg.DBErr == nil || !strings.Contains(cfg.DBErr.Error(), "only for kind = \"command\"") {
			t.Fatalf("%s under supabase: %v", key, cfg.DBErr)
		}
	}
}

func TestResetLineReplacesTheCLIResetForResetUseFollowAndProof(t *testing.T) {
	var ran []string
	oldLine := repoLine
	repoLine = func(dir, line string) error { ran = append(ran, line); return nil }
	t.Cleanup(func() { repoLine = oldLine })

	f := &fakeSupabase{statusEv: localStatus}
	f.install(t)
	cfg, lane := resetLaneRepo(t, "bash scripts/reset.sh")
	seed := func(dir, line string) error { return nil }

	for _, sub := range []string{"reset", "use"} {
		ran = nil
		if _, err := runDB(sub, cfg, lane, newDBDriver(*cfg.DB, lane), seed, false); err != nil {
			t.Fatalf("%s: %v", sub, err)
		}
		if !reflect.DeepEqual(ran, []string{"bash scripts/reset.sh"}) {
			t.Fatalf("%s ran %v", sub, ran)
		}
	}
	ran = nil
	if _, err := followDB(lane, cfg, dbForceReset, seed); err != nil || len(ran) != 1 {
		t.Fatalf("follow: %v %v", err, ran)
	}
	ran = nil
	if _, err := resetDB(cfg, lane, dbDriverFor(*cfg.DB, lane), seed); err != nil || len(ran) != 1 {
		t.Fatalf("proof path: %v %v", err, ran)
	}
	if got := f.resets(); len(got) != 0 {
		t.Fatalf("the CLI reset ran as well: %v", got)
	}
}

func TestResetLineStillRefusesANonLocalTargetFirst(t *testing.T) {
	var ran []string
	oldLine := repoLine
	repoLine = func(dir, line string) error { ran = append(ran, line); return nil }
	t.Cleanup(func() { repoLine = oldLine })
	f := &fakeSupabase{statusEv: "DB_URL=\"postgresql://postgres.abcdefgh:pw@aws-0-eu.pooler.supabase.com:5432/postgres\"\n"}
	f.install(t)
	cfg, lane := resetLaneRepo(t, "bash scripts/reset.sh")
	_, err := runDB("reset", cfg, lane, newDBDriver(*cfg.DB, lane), nil, true)
	if err == nil || !strings.Contains(err.Error(), "not local") {
		t.Fatalf("err %v", err)
	}
	if len(ran) != 0 || len(f.resets()) != 0 {
		t.Fatalf("a hosted target is never reset: line %v cli %v", ran, f.resets())
	}
}

func TestWithoutAResetLineTheCLIResets(t *testing.T) {
	oldLine := repoLine
	repoLine = func(dir, line string) error { t.Fatalf("no repo line expected: %s", line); return nil }
	t.Cleanup(func() { repoLine = oldLine })
	f := &fakeSupabase{statusEv: localStatus}
	f.install(t)
	cfg, lane := resetLaneRepo(t, "")
	if _, err := runDB("reset", cfg, lane, newDBDriver(*cfg.DB, lane), func(string, string) error { return nil }, false); err != nil {
		t.Fatal(err)
	}
	if got := f.resets(); !reflect.DeepEqual(got, []string{"cli:db reset --local"}) {
		t.Fatalf("resets %v", got)
	}
}

func TestAFailedResetShowsTheErrorNotTheFirstProgressLine(t *testing.T) {
	f := &fakeSupabase{statusEv: localStatus, failOn: "db reset", failWith: "supabase db: Resetting local database...\nApplying migration 3\nMigrationApplyError: column \"tss\" does not exist (postgresql://postgres:pw-secret-1@127.0.0.1:54322/postgres)"}
	f.install(t)
	cfg, lane := resetLaneRepo(t, "")
	_, err := runDB("reset", cfg, lane, newDBDriver(*cfg.DB, lane), func(string, string) error { return nil }, false)
	if err == nil || !strings.Contains(err.Error(), `column "tss" does not exist`) {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), "pw-secret-1") {
		t.Fatalf("a database value leaked: %v", err)
	}
}

func progressThenError(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	return "echo 'Resetting local database...' >&2; echo 'Applying migration 3' >&2; echo 'MigrationApplyError: column \"tss\" does not exist' >&2; exit 1"
}

func TestAFailingRepoLineShowsTheTailOfItsOutput(t *testing.T) {
	(&fakeSupabase{}).install(t)
	line := progressThenError(t)
	for name, err := range map[string]error{
		"reset line":    supabaseDriver{dir: t.TempDir(), resetLine: line}.reset(),
		"command line":  commandDriver{dir: t.TempDir(), cfg: DBCfg{Up: line}}.up(),
		"seed or check": runCheckLine(t.TempDir(), line),
	} {
		if err == nil || !strings.Contains(err.Error(), `column "tss" does not exist`) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAFailingCLIShowsTheTailOfItsOutput(t *testing.T) {
	line := progressThenError(t)
	_, err := runTimeout(t.TempDir(), 10*time.Second, "sh", "-c", line)
	if err == nil || !strings.Contains(err.Error(), `column "tss" does not exist`) {
		t.Fatalf("err %v", err)
	}
}

func TestLastLinesKeepsTheEndNotTheStart(t *testing.T) {
	in := "one\n\ntwo\r\nthree\nfour\nfive\nsix\nseven\n\n"
	if got := lastLines(in, 5); got != "three\nfour\nfive\nsix\nseven" {
		t.Fatalf("got %q", got)
	}
	if got := lastLines("  only  ", 5); got != "only" {
		t.Fatalf("got %q", got)
	}
}
