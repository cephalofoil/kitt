package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type doctorWorld struct {
	t      *testing.T
	cfg    RepoConfig
	lane   Lane
	db     *fakeDB
	env    doctorEnv
	ran    []string
	failOn string
}

// newDoctorWorld is a healthy lane: every check passes until a test breaks one thing.
func newDoctorWorld(t *testing.T) *doctorWorld {
	t.Helper()
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	w := &doctorWorld{t: t, db: localFake()}
	useFake(t, w.db)
	w.cfg = RepoConfig{Name: "r", Base: "main", DB: &DBCfg{Kind: dbSupabase, Check: []string{"check-seed"}},
		Apps: []App{
			{Name: "api", Kind: "backend", Dir: "apps/api", Port: 8000, Dev: "serve", Setup: []string{"install"}},
			{Name: "mobile", Kind: "expo", Dir: "apps/mobile", Port: 8081, Dev: "expo", EnvOut: ".env.development.local", Setup: []string{"install"}},
		},
		Doctor: DoctorCfg{Check: []DoctorCheckCfg{{Name: "e2e", Run: "e2e --version", Fix: "bun add -d e2e"}}},
	}
	w.lane = Lane{Repo: "r", Name: "one", Path: dir, Main: dir, Slot: 1, Managed: true, State: &LaneState{Setup: []string{"api", "mobile"}}}
	if err := os.MkdirAll(filepath.Join(dir, "apps/mobile"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "apps/mobile/.env.development.local"), []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setDBOwner(w.lane)
	w.env = doctorEnv{
		lookPath: func(name string) (string, error) { return "/bin/" + name, nil },
		docker:   func() error { return nil },
		device:   func(RepoConfig) (device, error) { return device{}, nil },
		runLine: func(dir, line string) error {
			w.ran = append(w.ran, line)
			if w.failOn != "" && strings.Contains(line, w.failOn) {
				return errors.New("exit 1")
			}
			return nil
		},
	}
	return w
}

func (w *doctorWorld) checks() []DoctorCheck { return laneChecks(w.cfg, w.lane, w.env) }

func find(checks []DoctorCheck, name string) (DoctorCheck, bool) {
	for _, c := range checks {
		if strings.Contains(c.Name, name) {
			return c, true
		}
	}
	return DoctorCheck{}, false
}

func TestDoctorHealthyLanePassesEverything(t *testing.T) {
	w := newDoctorWorld(t)
	checks := w.checks()
	for _, want := range []string{"setup", "supabase", "docker", "database up", "database owner", "migrations", "seed", "hosted", "env_out", "device", "e2e"} {
		c, ok := find(checks, want)
		if !ok || !c.OK || c.Fix != "" {
			t.Errorf("%q: %+v (found %v)", want, c, ok)
		}
	}
}

func TestDoctorEachFailureNamesItsFix(t *testing.T) {
	for name, tc := range map[string]struct {
		break_ func(w *doctorWorld)
		check  string
		fix    string
	}{
		"no supabase CLI": {func(w *doctorWorld) {
			w.env.lookPath = func(string) (string, error) { return "", errors.New("not found") }
		}, "supabase", "install"},
		"docker not answering": {func(w *doctorWorld) { w.env.docker = func() error { return errors.New("down") } }, "docker", "Docker"},
		"database down":        {func(w *doctorWorld) { w.db.upNow = false }, "database up", "kitt db up"},
		"another owner": {func(w *doctorWorld) {
			setDBOwner(Lane{Repo: "r", Name: "other", Path: "/lanes/other"})
		}, "database owner", "kitt db use"},
		"no owner": {func(w *doctorWorld) {
			_ = updateState(func(s *State) { s.DBOwner = nil })
		}, "database owner", "kitt db use"},
		"pending migrations": {func(w *doctorWorld) { w.db.pend = []string{"20261130000000"} }, "migrations", "kitt db use"},
		"seed missing":       {func(w *doctorWorld) { w.failOn = "check-seed" }, "seed", "kitt db seed"},
		"hosted record": {func(w *doctorWorld) {
			w.lane.State.Hosted = &HostedState{Uses: []HostedUse{{App: "api", Key: "DATABASE_URL", Host: "h"}, {App: "mobile", Key: "K", Host: "h"}}}
		}, "hosted", "kitt down"},
		"env_out missing": {func(w *doctorWorld) {
			_ = os.Remove(filepath.Join(w.lane.Path, "apps/mobile/.env.development.local"))
		}, "env_out", "kitt up"},
		"no device": {func(w *doctorWorld) {
			w.env.device = func(RepoConfig) (device, error) { return device{}, errors.New("no device") }
		}, "device", "emulator"},
		"setup missing":    {func(w *doctorWorld) { w.lane.State.Setup = []string{"api"} }, "setup", "kitt setup"},
		"repo check fails": {func(w *doctorWorld) { w.failOn = "e2e" }, "e2e", "bun add -d e2e"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDoctorWorld(t)
			tc.break_(w)
			c, ok := find(w.checks(), tc.check)
			if !ok || c.OK || !strings.Contains(c.Fix, tc.fix) {
				t.Fatalf("%+v (found %v), want a failure whose fix says %q", c, ok, tc.fix)
			}
		})
	}
}

func TestDoctorHostedRecordNamesTheApps(t *testing.T) {
	w := newDoctorWorld(t)
	w.lane.State.Hosted = &HostedState{Uses: []HostedUse{{App: "api", Host: "h"}, {App: "mobile", Host: "h"}}}
	c, _ := find(w.checks(), "hosted")
	if !strings.Contains(c.Fix, "api") || !strings.Contains(c.Fix, "mobile") {
		t.Fatalf("%+v", c)
	}
}

func TestDoctorEnvOutSymlinkIsNotOK(t *testing.T) {
	w := newDoctorWorld(t)
	path := filepath.Join(w.lane.Path, "apps/mobile/.env.development.local")
	target := filepath.Join(w.lane.Path, "main.env")
	_ = os.WriteFile(target, []byte("A=1\n"), 0o600)
	_ = os.Remove(path)
	if err := os.Symlink(target, path); err != nil {
		t.Skip("no symlinks:", err)
	}
	c, _ := find(w.checks(), "env_out")
	if c.OK || !strings.Contains(c.Fix, "symlink") {
		t.Fatalf("%+v", c)
	}
}

func TestDoctorSkipsWhatDoesNotApply(t *testing.T) {
	w := newDoctorWorld(t)
	w.cfg.DB, w.cfg.Doctor = nil, DoctorCfg{}
	w.cfg.Apps = w.cfg.Apps[:1] // no expo app, no env_out
	for _, c := range w.checks() {
		for _, not := range []string{"database", "supabase", "docker", "env_out", "device", "migrations", "seed"} {
			if strings.Contains(c.Name, not) {
				t.Errorf("%q does not apply here: %+v", not, c)
			}
		}
	}
}

func TestDoctorCommandKindNeedsNoSupabaseOrDocker(t *testing.T) {
	w := newDoctorWorld(t)
	w.cfg.DB = &DBCfg{Kind: dbCommand, Up: "u", Down: "d", Status: "s", Env: "e"}
	w.env.lookPath = func(string) (string, error) { return "", errors.New("none") }
	w.env.docker = func() error { return errors.New("down") }
	for _, c := range w.checks() {
		if (strings.Contains(c.Name, "supabase") || strings.Contains(c.Name, "docker")) && !c.OK {
			t.Fatalf("a command database is not Supabase: %+v", c)
		}
	}
	if _, ok := find(w.checks(), "supabase"); ok {
		t.Fatal("no supabase check for the command kind")
	}
}

func TestDoctorBadDBConfigIsOneFailure(t *testing.T) {
	w := newDoctorWorld(t)
	w.cfg.DBErr = errors.New("[db] needs kind")
	c, ok := find(w.checks(), "database config")
	if !ok || c.OK || !strings.Contains(c.Fix, "needs kind") {
		t.Fatalf("%+v", c)
	}
}

func TestDoctorUnmanagedLane(t *testing.T) {
	w := newDoctorWorld(t)
	w.lane.Managed = false
	c, _ := find(w.checks(), "lane")
	if c.OK || !strings.Contains(c.Fix, "kitt adopt") {
		t.Fatalf("%+v", c)
	}
}

func TestDoctorChecksFromConfigParse(t *testing.T) {
	cfg := configFrom(t, "[[doctor.check]]\nname = \"e2e\"\nrun = \"bunx e2e --version\"\nfix = \"bun add -d @e2e-dev/cli\"\n[[doctor.check]]\nname = \"cli\"\nrun = \"mytool --help\"\n")
	if len(cfg.Doctor.Check) != 2 || cfg.Doctor.Check[0].Name != "e2e" || cfg.Doctor.Check[0].Fix != "bun add -d @e2e-dev/cli" || cfg.Doctor.Check[1].Run != "mytool --help" {
		t.Fatalf("%+v", cfg.Doctor)
	}
}

func TestDoctorRepoCheckDownDatabasePlaceholderDoesNotRun(t *testing.T) {
	w := newDoctorWorld(t)
	w.cfg.Doctor = DoctorCfg{Check: []DoctorCheckCfg{{Name: "dbtool", Run: "tool --url {db:DB_URL}", Fix: "install tool"}}}
	w.db.upNow = false
	c, _ := find(w.checks(), "dbtool")
	if c.OK || !strings.Contains(c.Fix, "kitt db up") {
		t.Fatalf("%+v", c)
	}
	for _, line := range w.ran {
		if strings.Contains(line, "tool --url") {
			t.Fatalf("the check ran with the database down: %v", w.ran)
		}
	}
	w.db.upNow = true
	c, _ = find(w.checks(), "dbtool")
	if !c.OK || !strings.Contains(strings.Join(w.ran, "|"), "tool --url "+localDBURL) {
		t.Fatalf("%+v ran %v", c, w.ran)
	}
}

func TestDoctorOnlyReads(t *testing.T) {
	w := newDoctorWorld(t)
	w.db.pend = []string{"1"}
	w.db.upNow = false
	w.checks()
	w.db.upNow = true
	w.checks()
	if got := mutating(w.db.calls); len(got) != 0 {
		t.Fatalf("doctor changed the database: %v", got)
	}
	if loadState().DBDump["r"] != "" {
		t.Fatal("doctor wrote state")
	}
}

func TestDoctorLaneCommandExitCodeAndJSON(t *testing.T) {
	lane := guardRepo(t, "", "PLAIN=1\n")
	old := doctorEnvNow
	t.Cleanup(func() { doctorEnvNow = old })
	good := doctorEnv{
		lookPath: func(string) (string, error) { return "/x", nil },
		docker:   func() error { return nil },
		device:   func(RepoConfig) (device, error) { return device{}, nil },
		runLine:  func(string, string) error { return nil },
	}
	doctorEnvNow = good

	var err error
	out := captureStdout(t, func() { err = cmdDoctorLane(nil, false) })
	if err != nil || !strings.Contains(out, "✓ ") || strings.Contains(out, "✗") {
		t.Fatalf("healthy: %v\n%s", err, out)
	}

	bad := good
	bad.runLine = func(string, string) error { return errors.New("x") }
	doctorEnvNow = bad
	_ = os.WriteFile(filepath.Join(lane.Path, "kitt.toml"), []byte("name = \"example-app\"\n[[doctor.check]]\nname = \"tool\"\nrun = \"tool\"\nfix = \"install tool\"\n"), 0o644)
	out = captureStdout(t, func() { err = cmdDoctorLane(nil, false) })
	if err == nil || !strings.Contains(out, "✗ tool  fix: install tool") {
		t.Fatalf("failing: %v\n%s", err, out)
	}

	out = captureStdout(t, func() { err = cmdDoctorLane(nil, true) })
	var rows []map[string]any
	if jerr := json.Unmarshal([]byte(out), &rows); jerr != nil || err == nil {
		t.Fatalf("json: %v %v\n%s", jerr, err, out)
	}
	for _, row := range rows {
		if _, ok := row["name"].(string); !ok {
			t.Fatalf("row %v", row)
		}
		if _, ok := row["ok"].(bool); !ok {
			t.Fatalf("row %v", row)
		}
		if _, ok := row["fix"].(string); !ok {
			t.Fatalf("row %v", row)
		}
	}
	last := rows[len(rows)-1]
	if last["name"] != "tool" || last["ok"] != false || last["fix"] != "install tool" {
		t.Fatalf("last %v", last)
	}
}

func TestDoctorWarnsAboutAStaleClient(t *testing.T) {
	for state, want := range map[string]struct{ ok, warn bool }{
		"current": {true, false}, "unknown": {true, false}, "stale": {true, true}, "missing": {false, false},
	} {
		w := newDoctorWorld(t)
		w.env.client = func(Lane, RepoConfig, App, device) ClientStatus { return ClientStatus{State: state} }
		c, found := find(w.checks(), "dev client")
		if !found || c.OK != want.ok || c.Warn != want.warn {
			t.Errorf("%s: %+v (found %v), want ok %v, warn %v", state, c, found, want.ok, want.warn)
		}
		if says := strings.Contains(c.Fix, "kitt client build one"); says != (state == "stale" || state == "missing") {
			t.Errorf("%s: fix %q", state, c.Fix)
		}
	}
}
