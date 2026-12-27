package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// dbMode says what a lease-taking start does to the database.
type dbMode int

const (
	dbFollow     dbMode = iota // what [db] follow says
	dbForceReset               // reset for this lane whatever follow says (kitt claim --reset)
	dbSkip                     // leave the database alone (the caller does its own, or --keep-db)
)

var errNoReset = errors.New("[db] has no `reset` line, so kitt never resets this database")

// followMode is "stack" or "manual": the stack in single mode unless [db] says otherwise.
func (d DBCfg) followMode(stack StackCfg) string {
	if d.Follow != "" {
		return d.Follow
	}
	if stack.single() {
		return "stack"
	}
	return "manual"
}

func (d DBCfg) snapshot() bool { return d.Snapshot == nil || *d.Snapshot }

// dumpPath is where the one data dump of a repo goes: kitt's own folder, never the repo.
func dumpPath(repo string) string {
	stamp := time.Now().UTC().Format("20060102-150405")
	return filepath.Join(configDir(), "db-dumps", repo+"-"+stamp+".sql")
}

// dbTargetLocal refuses what kitt must never wipe: a database any of whose addresses is
// not positively local. There is no override; resetting a hosted database is not kitt's job.
func dbTargetLocal(cfg RepoConfig, env map[string]string) error {
	if bad := nonLocalTargets(cfg.DB.Local, env); len(bad) > 0 {
		return fail("refusing to reset: the database target is not local\n%s\n%skitt never resets a hosted database, with or without --hosted", strings.Join(bad, "\n"), localLine(cfg.DB.Local))
	}
	return nil
}

// resetDB brings the database to this lane's migrations and seed: the target is checked
// first, the first reset in a repo dumps the data, then reset and the seed lines. A
// failure at any step stops there and is the error. Every reset records the lane whose
// migrations it applied as the database's owner, so the next start sees whose schema it holds.
func resetDB(cfg RepoConfig, lane Lane, d dbDriver, runLine func(dir, line string) error) ([]string, error) {
	if !d.canReset() {
		return nil, errNoReset
	}
	var lines []string
	if !d.isUp() {
		if err := d.up(); err != nil {
			return nil, err
		}
		lines = append(lines, "database  up")
	}
	env, err := d.env()
	if errors.Is(err, errDBDown) {
		return lines, fail("not reset: the database did not come up")
	}
	if err != nil {
		return lines, fail("not reset: the database's address could not be read: %s", scrubbed(cfg, nil, err))
	}
	if err := dbTargetLocal(cfg, env); err != nil {
		return lines, err
	}

	if cfg.DB.snapshot() && loadState().DBDump[lane.Repo] == "" {
		path := dumpPath(lane.Repo)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return lines, err
		}
		if err := d.dump(path); err != nil {
			return lines, fail("not reset: the data dump before the first reset failed: %s", scrubbed(cfg, env, err))
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return lines, fail("not reset: the data dump %s was not written: %v", path, err)
		}
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			return lines, fail("not reset: the data dump %s is empty", path)
		}
		_ = updateState(func(s *State) {
			if s.DBDump == nil {
				s.DBDump = map[string]string{}
			}
			s.DBDump[lane.Repo] = path
		})
		lines = append(lines, "dump      "+path+"  (the data as it was before kitt's first reset)")
	}

	if err := d.reset(); err != nil {
		return lines, fail("reset failed: %s", scrubbed(cfg, env, err))
	}
	lines = append(lines, "reset     the database holds "+lane.Name+"'s migrations")

	// A fresh reset has the seed.sql-style data of the project; the repo's own seed lines come after.
	seeded := cfg
	if refs := dbRefsIn(cfg.DB.Seed); len(refs) > 0 {
		env, err := d.env()
		if err != nil {
			return lines, err
		}
		if seeded, err = cfg.fillDB(env, refs); err != nil {
			return lines, err
		}
	}
	for _, written := range cfg.DB.Seed {
		shown := seeded.shown(written, App{}, lane)
		warnSemicolon(written)
		if err := runLine(lane.Path, seeded.expand(written, App{}, lane)); err != nil {
			return lines, fail("seed failed: %s: %s", shown, seeded.scrub(err.Error()))
		}
		lines = append(lines, "seeded    "+shown)
	}
	setDBOwner(lane)
	return append(lines, "owner     "+lane.Name), nil
}

// scrubbed is a driver's error with the database's own values put back as {db:KEY}.
func scrubbed(cfg RepoConfig, env map[string]string, err error) string {
	cfg.dbVals = env
	return cfg.scrub(err.Error())
}

func setDBOwner(lane Lane) {
	_ = updateState(func(s *State) {
		if s.DBOwner == nil {
			s.DBOwner = map[string]DBOwner{}
		}
		s.DBOwner[lane.Repo] = DBOwner{Lane: lane.key(), Name: lane.Name, At: time.Now()}
	})
}

// followDB puts the database right for a lane taking the stack, after the old
// lane's servers stopped and before the new lane's start: another owner (or none)
// means `use`; this lane's own with pending migrations means migrate up; else nothing.
// An error aborts the start: apps never start against a half-reset database.
func followDB(lane Lane, cfg RepoConfig, mode dbMode, runLine func(dir, line string) error) ([]string, error) {
	if cfg.DB == nil || mode == dbSkip {
		return nil, nil
	}
	if cfg.DBErr != nil {
		return nil, cfg.DBErr
	}
	if mode == dbFollow && cfg.DB.followMode(cfg.Stack) != "stack" {
		return nil, nil
	}
	d := dbDriverFor(*cfg.DB, lane)
	if !d.canReset() {
		return []string{"database  [db] has no `reset` line: left as it is"}, nil
	}
	owner, owned := loadState().DBOwner[lane.Repo]
	if mode == dbForceReset || !owned || owner.Lane != lane.key() {
		return resetDB(cfg, lane, d, runLine)
	}
	var lines []string
	if !d.isUp() {
		if err := d.up(); err != nil {
			return nil, err
		}
		lines = append(lines, "database  up")
	}
	names, known, err := d.pending()
	if err != nil {
		return lines, err
	}
	if !known || len(names) == 0 {
		return lines, nil
	}
	if err := d.migrateUp(); err != nil {
		env, _ := d.env()
		return lines, fail("applying %d pending migrations failed: %s", len(names), scrubbed(cfg, env, err))
	}
	return append(lines, fmt.Sprintf("migrated  %d pending migrations applied, nothing wiped", len(names))), nil
}

// dbStateLines are what `kitt db status` adds about the repo's database: its owner and the dump.
func dbStateLines(repo string) []string {
	st := loadState()
	var lines []string
	if owner, ok := st.DBOwner[repo]; ok {
		lines = append(lines, "owner     "+owner.Name+" (the database holds its migrations)")
	}
	if path := st.DBDump[repo]; path != "" {
		if _, err := os.Stat(path); err == nil {
			lines = append(lines, "dump      "+path)
		}
	}
	return lines
}
