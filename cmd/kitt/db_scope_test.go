package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A command needs the database only for the lines it is about to run.

func scopedLane(t *testing.T, toml string) Lane {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kitt.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	return Lane{Name: "one", Path: dir, Main: dir, Managed: true}
}

const scopedToml = "[db]\nkind = \"supabase\"\n[[app]]\nname = \"api\"\nkind = \"backend\"\ndir = \".\"\nport = 8000\ndev = \"serve {db:DB_URL}\"\n%s[app.env]\nDATABASE_URL = \"{db:DB_URL}\"\n"

func TestCheckPassesWithDatabaseDownWhenOnlyAppEnvUsesIt(t *testing.T) {
	lane := scopedLane(t, strings.Replace(scopedToml, "%s", "checks = [\"true\"]\n", 1))
	f := &fakeDB{upNow: false}
	useFake(t, f)
	result, report := check(lane, true, "", false)
	if len(result.Failed) != 0 || result.Passed != 1 {
		t.Fatalf("a plain lint line must pass with the database down: %v\n%s", result.Failed, report)
	}
	if len(f.calls) != 0 {
		t.Fatalf("the driver was asked %v for lines that never use it", f.calls)
	}
}

func TestCheckLineWithDBPlaceholderNeedsTheDatabase(t *testing.T) {
	lane := scopedLane(t, strings.Replace(scopedToml, "%s", "checks = [\"test {db:DB_URL} = pg://x\"]\n", 1))
	f := &fakeDB{upNow: false}
	useFake(t, f)
	result, report := check(lane, true, "", false)
	if len(result.Failed) != 1 || !strings.Contains(report, "kitt db up") {
		t.Fatalf("failed %v\n%s", result.Failed, report)
	}
	f.upNow, f.values = true, map[string]string{"DB_URL": "pg://x"}
	if result, report = check(lane, true, "", false); len(result.Failed) != 0 || result.Passed != 1 {
		t.Fatalf("with the database up: %v\n%s", result.Failed, report)
	}
}

func TestStopLineWithDBPlaceholderIsFilledOrRefused(t *testing.T) {
	lane := scopedLane(t, "name = \"x\"\n")
	cfg := RepoConfig{DB: &DBCfg{Kind: dbSupabase}, Apps: []App{{Name: "api", Dir: ".", Stop: "echo {db:DB_URL} > stopped.txt"}}}
	f := &fakeDB{upNow: false}
	useFake(t, f)
	lines := stopApps(lane, cfg, cfg.Apps, false)
	if len(lines) != 1 || !strings.Contains(lines[0], "kitt db up") {
		t.Fatalf("down: %v", lines)
	}
	if _, err := os.Stat(filepath.Join(lane.Path, "stopped.txt")); err == nil {
		t.Fatal("a stop line with {db:KEY} unfilled must never run")
	}
	f.upNow, f.values = true, map[string]string{"DB_URL": "pg://x"}
	if lines = stopApps(lane, cfg, cfg.Apps, false); len(lines) != 1 || !strings.Contains(lines[0], "stopped") {
		t.Fatalf("up: %v", lines)
	}
	if data, _ := os.ReadFile(filepath.Join(lane.Path, "stopped.txt")); strings.TrimSpace(string(data)) != "pg://x" {
		t.Fatalf("stop line ran with %q", data)
	}
}

func TestSetupLineWithDBPlaceholderIsFilledOrRefused(t *testing.T) {
	lane := scopedLane(t, "name = \"x\"\n")
	cfg := RepoConfig{DB: &DBCfg{Kind: dbSupabase}, Apps: []App{{Name: "api", Dir: ".", Setup: []string{"echo {db:DB_URL} > setup.txt"}}}}
	f := &fakeDB{upNow: false}
	useFake(t, f)
	if ensureSetup(lane, cfg, cfg.Apps[0]) {
		t.Fatal("setup must refuse while the database is down")
	}
	if _, err := os.Stat(filepath.Join(lane.Path, "setup.txt")); err == nil {
		t.Fatal("a setup line with {db:KEY} unfilled must never run")
	}
	f.upNow, f.values = true, map[string]string{"DB_URL": "pg://x"}
	if !ensureSetup(lane, cfg, cfg.Apps[0]) {
		t.Fatal("setup with the database up")
	}
	if data, _ := os.ReadFile(filepath.Join(lane.Path, "setup.txt")); strings.TrimSpace(string(data)) != "pg://x" {
		t.Fatalf("setup line ran with %q", data)
	}
}

func TestOneDriverCallPerCommand(t *testing.T) {
	f := &fakeDB{upNow: true, pendOK: true, values: map[string]string{"DB_URL": "pg://x"}}
	useFake(t, f)
	cfg, lane := dbRepo()
	if _, err := cfg.withDB(lane, runTexts(cfg.Apps...)); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0] != "env" {
		t.Fatalf("withDB asked %v: env alone says whether it is up", f.calls)
	}
	f.calls = nil
	cfg.DB.Check = []string{"c {db:DB_URL}"}
	dbStatusLines(cfg, lane, f, func(string, string) error { return nil })
	envs := 0
	for _, c := range f.calls {
		if c == "env" {
			envs++
		}
		if c == "isUp" {
			t.Fatalf("status asked isUp: %v", f.calls)
		}
	}
	if envs != 1 {
		t.Fatalf("status asked for env %d times: %v", envs, f.calls)
	}
}
