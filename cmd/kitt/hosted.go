package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// HostedUse is one database variable of an app that points past this machine:
// where it comes from and what it points at (host and project ref, no secret).
type HostedUse struct {
	App    string `json:"app"`
	Key    string `json:"key"`
	Host   string `json:"host"`
	Ref    string `json:"ref,omitempty"`
	Source string `json:"source,omitempty"`
	Linked bool   `json:"linked,omitempty"`
}

// HostedState is what a lane was started with after --hosted, kept until the next start or kitt down.
type HostedState struct {
	At   time.Time   `json:"at"`
	Uses []HostedUse `json:"uses"`
}

// isLocalHost is a loopback address or a host that [db] local names exactly.
func isLocalHost(host string, local []string) bool {
	if host == "" {
		return false
	}
	if isLoopback(host) {
		return true
	}
	for _, name := range local {
		if strings.EqualFold(name, host) {
			return true
		}
	}
	return false
}

var refInDesc = regexp.MustCompile(`\(project ([^)]+)\)`)

// hostRef is the Supabase project ref a database value names, "" for any other host.
func hostRef(key, value string) string {
	desc := describeDB(value)
	if desc == "" && hostKey(key) {
		desc = describeHost(value)
	}
	if m := refInDesc.FindStringSubmatch(desc); m != nil {
		return m[1]
	}
	return ""
}

// hostedOffenders are the database variables of one app's effective env whose host is not local.
func hostedOffenders(app string, entries []EnvEntry, local []string) []HostedUse {
	var uses []HostedUse
	for _, e := range entries {
		hosts := e.Hosts
		if len(hosts) == 0 && e.Host != "" {
			hosts = []string{e.Host}
		}
		off := dbAddr{Hosts: hosts, Problem: e.Problem}.offence(local)
		if off == "" {
			continue
		}
		use := HostedUse{App: app, Key: e.Key, Host: off, Source: e.Source, Linked: e.Linked}
		if e.Problem == "" {
			use.Ref = hostRef(e.Key, e.Value)
		}
		uses = append(uses, use)
	}
	sort.Slice(uses, func(i, j int) bool { return uses[i].Key < uses[j].Key })
	return uses
}

func (u HostedUse) target() string {
	if u.Ref != "" {
		return u.Host + " (project " + u.Ref + ")"
	}
	return u.Host
}

// hostedRefusal names every offender, one per line, and the two ways out.
func hostedRefusal(uses []HostedUse, local []string) error {
	var b strings.Builder
	b.WriteString("refusing to start: a database variable points at a database that is not local\n")
	for _, u := range uses {
		source := u.Source
		if u.Linked {
			source += " (linked from the main checkout)"
		}
		fmt.Fprintf(&b, "  %s  %s  from %s  ->  %s\n", u.App, u.Key, source, u.target())
	}
	b.WriteString(localLine(local))
	b.WriteString("set the variable in kitt.toml from {db:KEY} to use the local database, or pass --hosted to start against this one on purpose")
	return fmt.Errorf("%s", b.String())
}

// localLine says which hosts [db] local adds beside loopback, so a widened list shows in every refusal; "" when none.
func localLine(local []string) string {
	if len(local) == 0 {
		return ""
	}
	return "[db] local also counts as this machine: " + strings.Join(local, ", ") + "\n"
}

// guardHosted is the one place that decides whether apps may start against a
// database kitt did not start: only in a repo with [db], over each app's
// effective env. With hosted it returns what was allowed through, to record.
func guardHosted(lane Lane, cfg RepoConfig, apps []App, hosted bool) ([]HostedUse, error) {
	if cfg.DB == nil {
		return nil, nil
	}
	var uses []HostedUse
	for _, app := range apps {
		root := lane.Path
		if app.Shared {
			root = lane.Main
		}
		read := func(rel string) (string, bool) {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			return string(data), err == nil
		}
		uses = append(uses, hostedOffenders(app.Name, effectiveEnv(cfg, app, lane, read), cfg.DB.Local)...)
	}
	if len(uses) > 0 && !hosted {
		return nil, hostedRefusal(uses, cfg.DB.Local)
	}
	return uses, nil
}

// wantedApps are the apps a start without names runs (what the lane is about and
// what it has changed files of), or the ones named, that have a dev line.
func wantedApps(lane Lane, cfg RepoConfig, only []string) []App {
	touched := map[string]bool{}
	if len(only) == 0 && !lane.IsMain {
		for _, app := range touchedApps(lane, cfg) {
			touched[app.Name] = true
		}
	}
	var apps []App
	for _, app := range cfg.Apps {
		if app.Dev == "" {
			continue
		}
		named := false
		for _, name := range only {
			named = named || name == app.Name
		}
		if (len(only) == 0 && (lane.wants(app) || touched[app.Name])) || named {
			apps = append(apps, app)
		}
	}
	return apps
}

// hostedCheck runs the guard for what a command is about to start, before it takes
// the stack from anyone: the same decision upApps makes.
func hostedCheck(lane Lane, only []string, hosted bool) ([]HostedUse, error) {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.DB == nil {
		return nil, nil
	}
	if cfg.DBErr != nil {
		return nil, cfg.DBErr
	}
	apps := wantedApps(lane, cfg, only)
	cfg, err := cfg.withDB(lane, runTexts(apps...))
	if err != nil {
		return nil, err
	}
	return guardHosted(lane, cfg, apps, hosted)
}

// setHosted updates the lane's record for the given apps only: their entries are
// replaced by uses (none when they start local), every other app keeps its own.
// The lane is hosted while any entry remains.
func setHosted(lane Lane, apps []string, uses []HostedUse) {
	_ = updateState(func(s *State) {
		entry := s.Lanes[lane.key()]
		if entry == nil && len(uses) == 0 {
			return
		}
		if entry == nil {
			entry = s.laneEntry(lane)
		}
		var kept []HostedUse
		if entry.Hosted != nil {
			for _, u := range entry.Hosted.Uses {
				replaced := false
				for _, name := range apps {
					replaced = replaced || u.App == name
				}
				if !replaced {
					kept = append(kept, u)
				}
			}
		}
		kept = append(kept, uses...)
		if len(kept) == 0 {
			entry.Hosted = nil
			return
		}
		entry.Hosted = &HostedState{At: time.Now(), Uses: kept}
	})
}

// hostedLine is the line `kitt status` and `kitt db status` start with.
func hostedLine(h *HostedState) string {
	var parts []string
	for _, u := range h.Uses {
		parts = append(parts, u.App+" "+u.Key+" -> "+u.target())
	}
	return "hosted    started against a hosted database: " + strings.Join(parts, "; ")
}

// hostedMark is the dashboard row's marker for a lane started hosted.
func hostedMark(row LaneView) string {
	if row.State == nil || row.State.Hosted == nil {
		return ""
	}
	return red.Render(" hosted")
}

// withHostedEnv adds the repo's [db.hosted_env] (read-only options, best effort)
// to an app's env when the database it is started with is hosted.
func withHostedEnv(cfg RepoConfig, app App, lane Lane, env map[string]string, uses []HostedUse) {
	if cfg.DB == nil || len(uses) == 0 {
		return
	}
	for key, value := range cfg.DB.HostedEnv {
		env[key] = cfg.expand(value, app, lane)
	}
}
