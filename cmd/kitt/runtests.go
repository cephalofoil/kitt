package main

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// TestCfg is a repo's `[test]` section: the lines each layer of tests runs,
// from the lane's root, with kitt's placeholders filled.
type TestCfg struct {
	Unit []string `toml:"unit"`
	DB   []string `toml:"db"`
	E2E  []string `toml:"e2e"`
}

// ShipCfg is a repo's `[ship]` section: the pull request's title and body, as
// templates, and whether the lanes' agents and pr-watch's key open it as a
// draft too (kitt ship always does).
type ShipCfg struct {
	Draft bool   `toml:"draft,omitempty"`
	Body  string `toml:"body"`
	Title string `toml:"title"`
}

// unknownKeys names a key kitt does not know under a section of kitt.toml.
func unknownKeys(meta toml.MetaData, section string) error {
	for _, key := range meta.Undecoded() {
		if len(key) > 0 && key[0] == section {
			return fail("[%s] has a key kitt does not know: %s", section, key.String())
		}
	}
	return nil
}

// testLayer is the layer a `kitt test` names: unit when none is.
func testLayer(opts map[string]string) (string, error) {
	var layers []string
	for _, name := range []string{"unit", "db", "e2e", "changed"} {
		if opts[name] != "" {
			layers = append(layers, name)
		}
	}
	switch len(layers) {
	case 0:
		return "unit", nil
	case 1:
		return layers[0], nil
	}
	return "", fail("one layer at a time: %s", "--"+strings.Join(layers, " and --"))
}

func cmdTest(args []string) error {
	rest, opts := flags(args, "unit", "db", "e2e", "changed")
	layer, err := testLayer(opts)
	if err != nil {
		return err
	}
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	return runTests(stdout{}, lane, loadRepoConfig(lane.Main, lane.Path), layer)
}

// testJob is one line to run: the label it is printed under, where it runs and the line as written.
type testJob struct {
	label, dir, line string
	app              App
}

// runTests runs one layer's lines one after the other, prints a line per test
// line like `kitt check`, and fails when any did.
func runTests(out io.Writer, lane Lane, cfg RepoConfig, layer string) error {
	if cfg.TestErr != nil {
		return cfg.TestErr
	}
	var jobs []testJob
	switch layer {
	case "changed":
		for _, app := range touchedApps(lane, cfg) {
			if len(app.Checks) > 0 {
				ensureSetup(lane, cfg, app)
			}
			dir := filepath.Join(lane.Path, filepath.FromSlash(app.Dir))
			for _, line := range app.Checks {
				jobs = append(jobs, testJob{app.Name, dir, line, app})
			}
		}
		if len(jobs) == 0 {
			fmt.Fprintln(out, "no touched app has checks to run")
			return nil
		}
	default:
		lines := map[string][]string{"unit": cfg.Test.Unit, "db": cfg.Test.DB, "e2e": cfg.Test.E2E}[layer]
		if layer == "db" {
			if err := prepareTestDB(out, lane, cfg); err != nil {
				return err
			}
		}
		if len(lines) == 0 {
			return fail("no %s lines: add `%s = [...]` under [test] in kitt.toml", layer, layer)
		}
		for _, line := range lines {
			jobs = append(jobs, testJob{layer, lane.Path, line, App{}})
		}
	}

	var texts []string
	for _, job := range jobs {
		texts = append(texts, job.line)
	}
	filled, err := cfg.withDB(lane, texts)
	if err != nil {
		fmt.Fprintf(out, "✗ %-8s %s\n", "database", err)
		return err
	}
	failed := 0
	for _, job := range jobs {
		shown := filled.shown(job.line, job.app, lane)
		started := time.Now()
		warnSemicolon(job.line)
		cmd := shell(job.dir, filled.expand(job.line, job.app, lane))
		var buf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &buf, &buf
		err := cmd.Run()
		took := time.Since(started).Round(100 * time.Millisecond)
		if err == nil {
			fmt.Fprintf(out, "✓ %-8s %s  %s\n", job.label, shown, took)
			continue
		}
		failed++
		fmt.Fprintf(out, "✗ %-8s %s  %s\n", job.label, shown, took)
		tail := strings.Split(strings.TrimRight(buf.String(), "\r\n"), "\n")
		if len(tail) > 30 {
			tail = tail[len(tail)-30:]
		}
		for _, l := range tail {
			fmt.Fprintf(out, "    %s\n", filled.scrub(strings.TrimRight(l, "\r")))
		}
	}
	if failed > 0 {
		return fail("%d of %d test lines failed", failed, len(jobs))
	}
	return nil
}

// prepareTestDB makes the database up and this lane's before the db lines run:
// started if it is down, then reset to the lane's migrations and seed when another
// lane owns it, nobody does, or migrations are pending. A target that is not local
// is never reset.
func prepareTestDB(out io.Writer, lane Lane, cfg RepoConfig) error {
	if err := cfg.dbReady(); err != nil {
		return err
	}
	d := dbDriverFor(*cfg.DB, lane)
	if !d.isUp() {
		if err := d.up(); err != nil {
			return err
		}
		fmt.Fprintln(out, "database  up")
	}
	apps := wantedApps(lane, cfg, nil)
	filled, err := cfg.withDB(lane, runTexts(apps...))
	if err != nil {
		return err
	}
	if _, err := guardHosted(lane, filled, apps, false); err != nil {
		return err
	}

	owner, owned := loadState().DBOwner[lane.Repo]
	other := owned && owner.Lane != lane.key()
	reset := !owned || other
	if !reset {
		names, known, err := d.pending()
		if err != nil {
			return err
		}
		reset = known && len(names) > 0
	}
	if !reset {
		return nil
	}
	if !d.canReset() {
		if other {
			return fail("the database holds %s's migrations and [db] has no `reset` line: put this lane's on it yourself, then run the tests", owner.Name)
		}
		fmt.Fprintln(out, "database  [db] has no `reset` line: left as it is")
		return nil
	}
	lines, err := resetDB(cfg, lane, d, runCheckLine)
	for _, line := range lines {
		fmt.Fprintln(out, line)
	}
	return err
}
