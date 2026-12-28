package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// The checks of an app are the repo's own: kitt.toml names them (or the app's
// package.json scripts do), kitt only decides which apps a lane touched.

// touchedApps are the apps with files changed on the lane: committed since it
// left the base branch, or not committed yet.
func touchedApps(lane Lane, cfg RepoConfig) []App {
	var files []string
	if base, err := run(lane.Path, "git", "merge-base", "HEAD", "origin/"+cfg.Base); err == nil {
		if out, err := run(lane.Path, "git", "diff", "--name-only", base); err == nil {
			files = append(files, strings.Split(out, "\n")...)
		}
	}
	if out, err := run(lane.Path, "git", "ls-files", "--others", "--exclude-standard"); err == nil {
		files = append(files, strings.Split(out, "\n")...)
	}
	return appsOf(files, cfg)
}

// appsOf are the apps these files belong to.
func appsOf(files []string, cfg RepoConfig) []App {
	var apps []App
	for _, app := range cfg.Apps {
		prefix := strings.Trim(filepath.ToSlash(app.Dir), "/") + "/"
		for _, file := range files {
			if file = strings.TrimSpace(file); file != "" && (app.Dir == "." || strings.HasPrefix(file, prefix)) {
				apps = append(apps, app)
				break
			}
		}
	}
	return apps
}

func cmdCheck(args []string) error {
	rest, opts := flags(args, "all", "strict", "json")
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	if handled, err := cmdCheckReport(lane, opts); handled {
		return err
	}
	result, report := check(lane, opts["all"] != "", opts["app"], true)
	if report != "" {
		fmt.Print(report)
	}
	if len(result.Failed) > 0 {
		return fail("%d of %d checks failed", len(result.Failed), result.Passed+len(result.Failed))
	}
	return nil
}

// check runs the checks of the lane's touched apps one after the other. With
// `live`, each result is printed as it lands and the report is empty.
func check(lane Lane, all bool, only string, live bool) (CheckResult, string) {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	apps := touchedApps(lane, cfg)
	if all {
		apps = cfg.Apps
	}
	run := runChecks(lane, cfg, apps, only, live, false)
	return run.Result, run.Report
}

// checkRun is what one run of the checks came to: the count the lane's state
// keeps, the text for a person, and each line and setup by itself.
type checkRun struct {
	Result CheckResult
	Report string
	Checks []CheckLine
	Setup  []CheckSetup
	// Problem is why no check could start (the database is down).
	Problem string
}

// runChecks runs the check lines of these apps, then the repo's own. A strict
// run does not start an app's checks when its setup failed.
func runChecks(lane Lane, cfg RepoConfig, apps []App, only string, live, strict bool) checkRun {
	var done checkRun
	var report strings.Builder
	say := func(format string, args ...any) {
		if live {
			fmt.Printf(format, args...)
		} else {
			fmt.Fprintf(&report, format, args...)
		}
	}

	head, _ := run(lane.Path, "git", "rev-parse", "HEAD")
	result := CheckResult{At: time.Now(), Commit: head, Tree: treeOf(lane.Path)}
	ran := 0
	// runLine runs one check line in dir, prints its result and records it.
	runLine := func(label, dir, written string, app App) {
		line := cfg.shown(written, app, lane)
		ran++
		started := time.Now()
		warnSemicolon(written)
		cmd := shell(dir, cfg.expand(written, app, lane))
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		elapsed := time.Since(started)
		took := elapsed.Round(100 * time.Millisecond)
		entry := CheckLine{App: label, Name: written, Command: line, Status: checkPassed, Ms: elapsed.Milliseconds()}
		if err != nil {
			entry.Status = checkFailed
			entry.Error = orText(cleanOutput(cfg.scrub(out.String())), err.Error())
		}
		done.Checks = append(done.Checks, entry)

		if err == nil {
			result.Passed++
			say("✓ %-8s %s  %s\n", label, line, took)
			return
		}
		result.Failed = append(result.Failed, label+": "+line)
		say("✗ %-8s %s  %s\n", label, line, took)
		lines := strings.Split(strings.TrimRight(out.String(), "\r\n"), "\n")
		if len(lines) > 30 {
			lines = lines[len(lines)-30:]
		}
		for _, l := range lines {
			say("    %s\n", cfg.scrub(strings.TrimRight(l, "\r")))
		}
	}

	var selected []App
	for _, app := range apps {
		if only == "" || app.Name == only {
			selected = append(selected, app)
		}
	}
	// Check lines never see an app's env: only their own lines need the database.
	var lines []string
	for _, app := range selected {
		lines = append(lines, app.Checks...)
	}
	if only == "" {
		lines = append(lines, cfg.Checks...)
	}
	var dbErr error
	if cfg, dbErr = cfg.withDB(lane, lines); dbErr != nil {
		result.Failed = append(result.Failed, "database: "+dbErr.Error())
		say("✗ %-8s %s\n", "database", dbErr)
		done.Checks = plannedLines(lane, cfg, selected, only == "")
		done.Problem = "database: " + cleanOutput(dbErr.Error())
		done.Result, done.Report = result, report.String()
		return done
	}

	for _, app := range selected {
		// A lane has every app's code, the shared ones included: check it where the change is.
		dir := filepath.Join(lane.Path, filepath.FromSlash(app.Dir))
		if len(app.Checks) > 0 {
			installed := ensureSetup(lane, cfg, app)
			done.Setup = append(done.Setup, setupOf(lane, app, installed))
			if strict && !installed {
				say("✗ %-8s setup failed: its checks did not run\n", app.Name)
				done.Checks = append(done.Checks, plannedLines(lane, cfg, []App{app}, false)...)
				continue
			}
		}
		for _, line := range app.Checks {
			runLine(app.Name, dir, line, app)
		}
	}
	// The repo's own checks (a linter over the diff) run after the apps', from the lane's root,
	// whichever apps were touched. `--app` narrows a run to one app and leaves them out.
	if only == "" {
		for _, line := range cfg.Checks {
			runLine("repo", lane.Path, line, App{})
		}
	}
	if ran == 0 {
		say("no checks to run: no app with checks was touched and the repo has no checks of its own (kitt check --all runs every app)\n")
	}

	_ = updateState(func(s *State) {
		entry := s.laneEntry(lane)
		if ran > 0 {
			entry.Checks = &result
		}
	})

	done.Result, done.Report = result, report.String()
	return done
}
