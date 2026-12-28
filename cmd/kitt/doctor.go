package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// DoctorCfg is kitt.toml's `[[doctor.check]]`: a repo's own checks for `kitt doctor --lane`.
type DoctorCfg struct {
	Check []DoctorCheckCfg `toml:"check"`
}

type DoctorCheckCfg struct {
	Name string `toml:"name"`
	// Run is a line run from the lane's root; exit 0 is a pass. {db:KEY} and the other placeholders are filled.
	Run string `toml:"run"`
	Fix string `toml:"fix"`
}

// DoctorCheck is one line of `kitt doctor --lane`.
type DoctorCheck struct {
	Name string `json:"name"`
	OK   bool   `json:"ok"`
	Fix  string `json:"fix"`
	// Warn is a check that passes but wants a look; Fix says what it is.
	Warn bool `json:"warn,omitempty"`
}

// doctorEnv is what the lane checks reach outside themselves for.
type doctorEnv struct {
	lookPath func(name string) (string, error)
	docker   func() error
	device   func(cfg RepoConfig) (device, error)
	runLine  func(dir, line string) error
	client   func(lane Lane, cfg RepoConfig, app App, dev device) ClientStatus
}

var doctorEnvNow = doctorEnv{
	lookPath: exec.LookPath,
	docker:   func() error { _, err := run("", "docker", "info"); return err },
	device:   pickDevice,
	runLine:  runCheckLine,
	client:   clientStatus,
}

// laneChecks looks at one lane and changes nothing: no database is started, reset or
// seeded, nothing is written. Each check is there only where it applies.
func laneChecks(cfg RepoConfig, lane Lane, env doctorEnv) []DoctorCheck {
	var out []DoctorCheck
	add := func(name string, ok bool, fix string) {
		if ok {
			fix = ""
		}
		out = append(out, DoctorCheck{Name: name, OK: ok, Fix: fix})
	}

	add("lane is set up as a lane", lane.Managed, "kitt adopt "+lane.Name)
	missing := missingSetup(lane, cfg)
	add("setup installed", len(missing) == 0, "kitt setup "+lane.Name+" ("+strings.Join(missing, ", ")+" not installed)")

	if cfg.DB != nil {
		out = append(out, dbChecks(cfg, lane, env)...)
	}

	for _, app := range cfg.Apps {
		if app.EnvOut == "" || !lane.wants(app) {
			continue
		}
		path := envOutPath(app, filepath.Join(lane.Path, filepath.FromSlash(app.Dir)))
		name := "env_out " + filepath.ToSlash(filepath.Join(app.Dir, app.EnvOut))
		info, err := os.Lstat(path)
		switch {
		case err != nil:
			add(name, false, "kitt up "+lane.Name+" writes it")
		case info.Mode()&os.ModeSymlink != 0:
			add(name, false, "it is a symlink, which is the main checkout's file: remove it and run kitt up "+lane.Name)
		default:
			add(name, true, "")
		}
	}

	if lane.hasExpo(cfg) {
		dev, err := env.device(cfg)
		add("device", err == nil, "start an emulator or boot a simulator: kitt doctor says which one kitt would use")
		if err == nil && env.client != nil {
			st := env.client(lane, cfg, *cfg.expo(), dev)
			// Unknown is no failure: a client built by hand may well be right. A stale one only warns.
			add("dev client", st.State != "missing", st.line()+": "+st.fix(lane))
			if st.State == "stale" {
				last := &out[len(out)-1]
				last.Warn, last.Fix = true, st.line()+": "+st.fix(lane)
			}
		}
	}

	for _, check := range cfg.Doctor.Check {
		out = append(out, repoCheck(cfg, lane, env, check))
	}
	return out
}

func dbChecks(cfg RepoConfig, lane Lane, env doctorEnv) []DoctorCheck {
	var out []DoctorCheck
	add := func(name string, ok bool, fix string) {
		if ok {
			fix = ""
		}
		out = append(out, DoctorCheck{Name: name, OK: ok, Fix: fix})
	}
	if cfg.DBErr != nil {
		return append(out, DoctorCheck{Name: "database config", Fix: cfg.DBErr.Error()})
	}
	if cfg.DB.Kind == dbSupabase {
		_, err := env.lookPath("supabase")
		add("supabase CLI", err == nil, "install the Supabase CLI (https://supabase.com/docs/guides/cli)")
		add("docker answers", env.docker() == nil, "start Docker: the local Supabase runs in it")
	}

	d := dbDriverFor(*cfg.DB, lane)
	_, envErr := d.env()
	up := envErr == nil || !isDown(envErr)
	add("database up", up, "kitt db up")

	owner := loadState().DBOwner[lane.Repo]
	add("database owner is this lane", owner.Lane == lane.key(), "kitt db use "+lane.Name+" (the database holds "+orText(owner.Name, "no lane")+"'s migrations)")

	if up {
		if names, known, err := d.pending(); err != nil {
			add("migrations applied", false, "kitt db status says why: "+err.Error())
		} else if known {
			add("migrations applied", len(names) == 0, fmt.Sprintf("%d pending: kitt db use %s, or apply them with the database's own migrate command", len(names), lane.Name))
		}
	} else {
		add("migrations applied", false, "kitt db up first")
	}

	if len(cfg.DB.Check) > 0 {
		ok := up
		fix := "kitt db up first"
		if up {
			checked, err := cfg.withDB(lane, cfg.DB.Check)
			fix = "kitt db seed " + lane.Name
			if err != nil {
				ok, fix = false, err.Error()
			}
			for _, line := range cfg.DB.Check {
				if !ok {
					break
				}
				warnSemicolon(line)
				ok = env.runLine(lane.Path, checked.expand(line, App{}, lane)) == nil
			}
		}
		add("seed present", ok, fix)
	}

	var apps []string
	if lane.State != nil && lane.State.Hosted != nil {
		seen := map[string]bool{}
		for _, u := range lane.State.Hosted.Uses {
			if !seen[u.App] {
				seen[u.App] = true
				apps = append(apps, u.App)
			}
		}
	}
	add("no hosted database", len(apps) == 0, strings.Join(apps, ", ")+" run against a hosted database: kitt down "+lane.Name)
	return out
}

func isDown(err error) bool { return errors.Is(err, errDBDown) }

// repoCheck runs one of the repo's own `[[doctor.check]]` lines from the lane's root.
func repoCheck(cfg RepoConfig, lane Lane, env doctorEnv, check DoctorCheckCfg) DoctorCheck {
	fix := check.Fix
	if fix == "" {
		fix = "`" + check.Run + "` failed"
	}
	filled, err := cfg.withDB(lane, []string{check.Run})
	if err != nil {
		return DoctorCheck{Name: check.Name, Fix: err.Error()}
	}
	warnSemicolon(check.Run)
	if env.runLine(lane.Path, filled.expand(check.Run, App{}, lane)) != nil {
		return DoctorCheck{Name: check.Name, Fix: fix}
	}
	return DoctorCheck{Name: check.Name, OK: true}
}

// cmdDoctorLane is `kitt doctor --lane [lane] [--json]`: one line per check, exit 1 when any fails.
func cmdDoctorLane(args []string, asJSON bool) error {
	lane, err := findLane(strings.Join(args, ""))
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	checks := laneChecks(cfg, lane, doctorEnvNow)
	failed := 0
	for _, c := range checks {
		if !c.OK {
			failed++
		}
	}
	if asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(checks); err != nil {
			return err
		}
	} else {
		for _, c := range checks {
			if c.Warn {
				fmt.Printf("! %s  warning: %s\n", c.Name, c.Fix)
			} else if c.OK {
				fmt.Printf("✓ %s\n", c.Name)
			} else {
				fmt.Printf("✗ %s  fix: %s\n", c.Name, c.Fix)
			}
		}
	}
	if failed > 0 {
		return fail("%d of %d checks failed for %s", failed, len(checks), lane.Name)
	}
	return nil
}
