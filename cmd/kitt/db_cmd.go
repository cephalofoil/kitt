package main

import (
	"errors"
	"fmt"
	"strings"
)

// cmdDB is `kitt db up | down | status | seed | reset | use [lane]`.
func cmdDB(args []string) error {
	if len(args) == 0 {
		return fail("kitt db up | down | status | seed | reset | use [lane]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "up", "down", "status", "seed", "reset", "use":
	default:
		return fail("kitt db %s is not a command: up, down, status, seed, reset or use", sub)
	}
	rest, opts := flags(rest, "hosted")
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if err := cfg.dbReady(); err != nil {
		return err
	}
	lines, err := runDB(sub, cfg, lane, dbDriverFor(*cfg.DB, lane), runCheckLine, opts["hosted"] != "")
	for _, line := range lines {
		fmt.Println(line)
	}
	return err
}

// dbReady is the error a command gives when kitt.toml has no usable [db].
func (c RepoConfig) dbReady() error {
	if c.DB == nil {
		return fail("kitt.toml has no [db] section: add one, see the Database section of kitt's README")
	}
	return c.DBErr
}

func runCheckLine(dir, line string) error {
	out, err := shell(dir, line).CombinedOutput()
	if err != nil {
		return fail("%s", lastLines(orText(string(out), err.Error()), errorTail))
	}
	return nil
}

// runDB is one `kitt db` subcommand over a driver: what it prints and whether it failed.
func runDB(sub string, cfg RepoConfig, lane Lane, d dbDriver, runLine func(dir, line string) error, hosted bool) ([]string, error) {
	switch sub {
	case "up":
		if d.isUp() {
			return []string{"database  already up"}, nil
		}
		if err := d.up(); err != nil {
			return nil, err
		}
		return []string{"database  up"}, nil
	case "down":
		if err := d.down(); err != nil {
			return nil, err
		}
		return []string{"database  stopped"}, nil
	case "seed":
		if len(cfg.DB.Seed) == 0 {
			return nil, fail("[db] has no `seed` lines: nothing to run")
		}
		// One driver call says whether it is up, where it points and what {db:KEY} gives.
		env, err := d.env()
		if errors.Is(err, errDBDown) {
			return nil, fail("the database is not up: run `kitt db up` first")
		}
		if err != nil {
			return nil, fail("not seeded: the database's address could not be read: %s", scrubbed(cfg, nil, err))
		}
		if bad := nonLocalTargets(cfg.DB.Local, env); len(bad) > 0 && !hosted {
			return nil, fail("refusing to seed: the database target is not local\n%s\n%spass --hosted to seed it on purpose", strings.Join(bad, "\n"), localLine(cfg.DB.Local))
		}
		if refs := dbRefsIn(cfg.DB.Seed); len(refs) > 0 {
			if cfg, err = cfg.fillDB(env, refs); err != nil {
				return nil, err
			}
		}
		var lines []string
		for _, written := range cfg.DB.Seed {
			shown := cfg.shown(written, App{}, lane)
			warnSemicolon(written)
			if err := runLine(lane.Path, cfg.expand(written, App{}, lane)); err != nil {
				return lines, fail("seed failed: %s: %s", shown, cfg.scrub(err.Error()))
			}
			lines = append(lines, "seeded    "+shown)
		}
		return lines, nil
	case "reset", "use":
		// Destructive: the target must be local and there is no --hosted for it. `use` is the explicit verb; both record the owner.
		return resetDB(cfg, lane, d, runLine)
	}
	return dbStatusLines(cfg, lane, d, runLine), nil
}

// dbStatusLines is `kitt db status`: one fact per line, then who owns the database and where its dump is.
func dbStatusLines(cfg RepoConfig, lane Lane, d dbDriver, runLine func(dir, line string) error) []string {
	return append(dbFacts(cfg, lane, d, runLine), dbStateLines(lane.Repo)...)
}

func dbFacts(cfg RepoConfig, lane Lane, d dbDriver, runLine func(dir, line string) error) []string {
	var lines []string
	if lane.State != nil && lane.State.Hosted != nil {
		lines = append(lines, hostedLine(lane.State.Hosted))
	}
	lines = append(lines, "kind      "+cfg.DB.Kind)
	if len(cfg.DB.Local) > 0 {
		lines = append(lines, "local     also counts as this machine: "+strings.Join(cfg.DB.Local, ", "))
	}
	env, envErr := d.env()
	if errors.Is(envErr, errDBDown) {
		down := "not known: the database is down (kitt db up)"
		return append(lines, "target    "+down, "up        no", "pending   "+down, "seed      "+down)
	}
	if envErr != nil {
		lines = append(lines, "target    not known: "+envErr.Error())
	} else {
		lines = append(lines, "target    "+dbTarget(*cfg.DB, env))
	}
	lines = append(lines, "up        yes")

	names, known, err := d.pending()
	switch {
	case err != nil:
		lines = append(lines, "pending   not known: "+err.Error())
	case !known:
		lines = append(lines, "pending   not reported by this driver")
	case len(names) == 0:
		lines = append(lines, "pending   none")
	default:
		lines = append(lines, fmt.Sprintf("pending   %d: %s", len(names), strings.Join(names, ", ")))
	}

	if len(cfg.DB.Check) == 0 {
		return append(lines, "seed      no `check` line in [db]")
	}
	checked := cfg
	if refs := dbRefsIn(cfg.DB.Check); len(refs) > 0 {
		if envErr != nil {
			return append(lines, "seed      not known: "+envErr.Error())
		}
		var err error
		if checked, err = cfg.fillDB(env, refs); err != nil {
			return append(lines, "seed      not known: "+err.Error())
		}
	}
	for _, written := range cfg.DB.Check {
		warnSemicolon(written)
		if err := runLine(lane.Path, checked.expand(written, App{}, lane)); err != nil {
			return append(lines, "seed      missing: "+checked.shown(written, App{}, lane)+": "+checked.scrub(err.Error()))
		}
	}
	return append(lines, "seed      present")
}

// dbTarget says where the driver's output points: local or hosted, the host and the project ref.
func dbTarget(cfg DBCfg, env map[string]string) string {
	for _, key := range append([]string{"DB_URL", "API_URL"}, sortedKeys(env)...) {
		value, ok := env[key]
		if !ok {
			continue
		}
		addr := parseDBAddr(key, value)
		if addr.Problem != "" {
			return "hosted  " + addr.offence(cfg.Local)
		}
		if len(addr.Hosts) == 0 {
			continue
		}
		if off := addr.offence(cfg.Local); off != "" {
			describe := describeDB(value)
			if describe == "" || addr.Hosts[0] != off {
				describe = describeHostname(off, "")
			}
			return "hosted  " + describe + hostsSuffix(addr, off)
		}
		return "local  " + describeHostname(addr.Hosts[0], "")
	}
	return "not known: the database's output has no address"
}

// hostsSuffix names the offending host when it is not the first one the value lists.
func hostsSuffix(addr dbAddr, off string) string {
	if addr.Hosts[0] == off {
		return ""
	}
	return " (the value also names " + off + ")"
}
