package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// {db:KEY} values can be real secrets (a service key): kitt runs the filled line but
// echoes the line as written in kitt.toml, and scrubs the values out of what a command
// printed. {port}, {lane} and the other placeholders stay filled where they were shown.

const sentinel = "S3CR3T-sentinel-value-123"

func secretFake() *fakeDB {
	f := localFake()
	f.values["SECRET"] = sentinel
	return f
}

func captureBoth(t *testing.T, fn func()) string {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	r, w, _ := os.Pipe()
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	fn()
	w.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-done
}

func noSentinel(t *testing.T, what, text string) {
	t.Helper()
	if strings.Contains(text, sentinel) {
		t.Errorf("%s printed the secret:\n%s", what, text)
	}
}

func TestSeedNeverPrintsADBValue(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := secretFake()
	useFake(t, f)
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Seed: []string{"KEY={db:SECRET} make seed {lane}"}}, "")
	lane := Lane{Repo: "r", Name: "one", Path: "/lane"}
	var ran []string
	lines, err := runDB("seed", cfg, lane, f, fixedRun("", &ran), false)
	if err != nil {
		t.Fatal(err)
	}
	noSentinel(t, "seed", strings.Join(lines, "\n"))
	if len(ran) != 1 || !strings.Contains(ran[0], sentinel) || !strings.Contains(ran[0], "make seed one") {
		t.Fatalf("the run line is the filled one: %v", ran)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "KEY={db:SECRET} make seed one") {
		t.Fatalf("shown as written, {lane} filled:\n%v", lines)
	}

	failing := func(dir, line string) error { return errors.New("exit 1: " + line) }
	_, err = runDB("seed", cfg, lane, f, failing, false)
	if err == nil {
		t.Fatal("seed should fail")
	}
	noSentinel(t, "a failed seed", err.Error())

	_, err = runDB("reset", cfg, lane, f, failing, false)
	if err == nil {
		t.Fatal("reset's seed should fail")
	}
	noSentinel(t, "reset's failed seed", err.Error())
	lines, _ = runDB("reset", cfg, lane, secretFake(), fixedRun("", &ran), false)
	noSentinel(t, "reset", strings.Join(lines, "\n"))
}

func TestDBStatusNeverPrintsADBValue(t *testing.T) {
	f := secretFake()
	useFake(t, f)
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Check: []string{"test {db:SECRET} = x"}}, "")
	got := strings.Join(dbStatusLines(cfg, Lane{Repo: "r", Name: "one"}, f, func(dir, line string) error {
		return errors.New("failed: " + line)
	}), "\n")
	noSentinel(t, "db status", got)
	if !strings.Contains(got, "seed      missing: test {db:SECRET} = x") {
		t.Fatalf("%s", got)
	}
}

func TestCheckNeverPrintsADBValue(t *testing.T) {
	toml := "[db]\nkind = \"supabase\"\n[[app]]\nname = \"api\"\nkind = \"backend\"\ndir = \".\"\nport = 8000\nchecks = [%s]\n"
	for name, checks := range map[string]string{
		"pass": `"true {db:SECRET} port-{port}"`,
		"fail": `"echo {db:SECRET}; exit 1"`,
	} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("sh lines")
			}
			lane := scopedLane(t, strings.Replace(toml, "%s", checks, 1))
			useFake(t, secretFake())
			result, report := check(lane, true, "", false)
			noSentinel(t, "check report", report)
			noSentinel(t, "check result", strings.Join(result.Failed, "\n"))
			live := captureBoth(t, func() { check(lane, true, "", true) })
			noSentinel(t, "live check", live)
			if name == "pass" && !strings.Contains(report, "true {db:SECRET} port-8000") {
				t.Fatalf("shown as written, {port} filled:\n%s", report)
			}
			if name == "fail" && len(result.Failed) != 1 {
				t.Fatalf("the failing line ran: %v", result.Failed)
			}
		})
	}
}

func TestDoctorNeverPrintsADBValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	lane := guardRepo(t, "[db]\nkind = \"supabase\"\ncheck = [\"echo {db:SECRET}; exit 1\"]\n[[doctor.check]]\nname = \"tool\"\nrun = \"echo {db:SECRET} >&2; exit 1\"\n[[doctor.check]]\nname = \"okay\"\nrun = \"true {db:SECRET}\"\n", "PLAIN=1\n")
	useFake(t, secretFake())
	old := doctorEnvNow
	t.Cleanup(func() { doctorEnvNow = old })
	doctorEnvNow = doctorEnv{
		lookPath: func(string) (string, error) { return "/x", nil },
		docker:   func() error { return nil },
		device:   func(RepoConfig) (device, error) { return device{}, nil },
		runLine:  runCheckLine,
	}
	for _, asJSON := range []bool{false, true} {
		var err error
		out := captureBoth(t, func() { err = cmdDoctorLane(nil, asJSON) })
		if err == nil {
			t.Fatal("two checks fail")
		}
		noSentinel(t, "doctor", out+err.Error())
		if !strings.Contains(out, "tool") {
			t.Fatalf("%s", out)
		}
	}
	_ = lane
}

func TestSetupNeverPrintsADBValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	for name, line := range map[string]string{"pass": "echo {db:SECRET} > setup.txt && echo {db:SECRET}", "fail": "echo {db:SECRET}; exit 1"} {
		t.Run(name, func(t *testing.T) {
			lane := scopedLane(t, "name = \"x\"\n")
			useFake(t, secretFake())
			cfg := RepoConfig{DB: &DBCfg{Kind: dbSupabase}, Apps: []App{{Name: "api", Dir: ".", Setup: []string{line}}}}
			out := captureBoth(t, func() { ensureSetup(lane, cfg, cfg.Apps[0]) })
			noSentinel(t, "setup", out)
			if !strings.Contains(out, "{db:SECRET}") {
				t.Fatalf("the line is shown as written:\n%s", out)
			}
			if name == "pass" {
				if data, _ := os.ReadFile(filepath.Join(lane.Path, "setup.txt")); strings.TrimSpace(string(data)) != sentinel {
					t.Fatalf("the filled line ran: %q", data)
				}
			}
		})
	}
}

func TestStopNeverPrintsADBValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	lane := scopedLane(t, "name = \"x\"\n")
	useFake(t, secretFake())
	cfg := RepoConfig{DB: &DBCfg{Kind: dbSupabase}, Apps: []App{{Name: "api", Dir: ".", Stop: "echo {db:SECRET}; exit 1"}}}
	lines := stopApps(lane, cfg, cfg.Apps, false)
	noSentinel(t, "stop", strings.Join(lines, "\n"))
	if len(lines) != 1 || !strings.Contains(lines[0], "stop failed") {
		t.Fatalf("the filled line ran and failed: %v", lines)
	}
}

func TestUpPrintDoesNotShowADBValue(t *testing.T) {
	lane := guardRepo(t, "[db]\nkind = \"supabase\"\n", "PLAIN=1\n")
	useFake(t, secretFake())
	cfg := loadRepoConfig(lane.Main, lane.Path)
	cfg.Apps[0].Dev = "serve {db:SECRET} {port}"
	_ = cfg
	toml := "[db]\nkind = \"supabase\"\n[[app]]\nname = \"api\"\nkind = \"backend\"\ndir = \".\"\nport = 8000\ndev = \"serve {db:SECRET} {port}\"\n"
	if err := os.WriteFile(filepath.Join(lane.Path, "kitt.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, _, err := upApps(lane, []string{"api"}, true, false, false)
	if err != nil {
		t.Fatal(err)
	}
	noSentinel(t, "up --print", strings.Join(lines, "\n"))
	if !strings.Contains(strings.Join(lines, "\n"), "serve {db:SECRET} 8000") {
		t.Fatalf("%v", lines)
	}
}

func TestScrubReplacesValuesByTheirPlaceholder(t *testing.T) {
	cfg := RepoConfig{dbVals: map[string]string{"SECRET": sentinel, "SHORT": "abc", "EMPTY": "", "URL": sentinel + "-longer"}}
	got := cfg.scrub("a " + sentinel + "-longer b " + sentinel + " c abc")
	if got != "a {db:URL} b {db:SECRET} c abc" {
		t.Fatalf("%q", got)
	}
}
