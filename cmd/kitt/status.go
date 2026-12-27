package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// cmdStatus is `kitt env`, `kitt who` and the lane's database target in one
// answer, for the lane named or the one the directory is in (the main checkout too).
func cmdStatus(args []string) error {
	rest, opts := flags(args, "json")
	lane, err := findLane(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if opts["json"] != "" {
		return json.NewEncoder(os.Stdout).Encode(laneStatusOf(lane, cfg, laneLinked(lane, cfg)))
	}

	kind := "lane"
	switch {
	case lane.IsMain:
		kind = "main checkout"
	case lane.State != nil && lane.State.ForkOf != "":
		kind = "fork of " + lane.State.ForkOf
	case !lane.Managed:
		kind = "worktree, not a lane yet (kitt adopt)"
	}
	if lane.State != nil && lane.State.Hosted != nil {
		fmt.Println(hostedLine(lane.State.Hosted))
	}
	fmt.Printf("lane      %s  (%s)\n", lane.Name, kind)
	fmt.Printf("path      %s\n", lane.Path)
	fmt.Printf("branch    %s\n", orText(lane.Branch, "(none)"))
	if lane.Managed {
		fmt.Printf("slot      %d\n", lane.Slot)
		fmt.Printf("KITT_LANE=%s\nKITT_SLOT=%d\nKITT_ROOT=%s\n", lane.Name, lane.Slot, lane.Path)
		for _, app := range cfg.Apps {
			if app.Port > 0 {
				fmt.Printf("KITT_PORT_%s=%d\n", strings.ToUpper(strings.ReplaceAll(app.Name, "-", "_")), app.port(lane.Slot))
			}
		}
	}

	for _, view := range stacks() {
		if view.Repo != lane.Repo {
			continue
		}
		line := strings.TrimSpace(strings.TrimPrefix(whoLine(view, currentEmulatorLock()), view.Repo))
		held := ""
		if view.Lease != nil && view.Lease.Lane == lane.key() {
			held = "  (this lane)"
		}
		fmt.Printf("stack     %s%s\n", line, held)
	}
	if emu := currentEmulatorLock(); emu != nil {
		fmt.Printf("emulator  %s since %s\n", emu.Name, ago(emu.At))
	} else {
		fmt.Printf("emulator  free\n")
	}
	if app := cfg.expo(); app != nil && lane.Managed && lane.hasExpo(cfg) {
		if dev, err := pickDevice(cfg); err == nil {
			st := clientStatus(lane, cfg, *app, dev)
			fmt.Printf("client    %s\n", st.line())
			if fix := st.fix(lane); fix != "" {
				fmt.Printf("          %s\n", fix)
			}
		}
	}

	if cfg.DB != nil {
		fmt.Printf("db        [db] %s: kitt db status\n", cfg.DB.Kind)
	}
	targets := dbTargets(lane, cfg)
	if len(targets) == 0 {
		fmt.Println("database  no database address in the lane's env files")
	}
	for _, t := range targets {
		fmt.Printf("database  %s\n", t)
	}
	return nil
}

// laneStatusJSON is `kitt status --json`: what a lane has to open, for a UI beside
// the agent (docs/contract.md). Null is "none".
type laneStatusJSON struct {
	V    int    `json:"v"`
	Repo string `json:"repo"`
	Lane string `json:"lane"`
	// Tracker is where the repo's pull requests (and its tickets) open: github or linear.
	Tracker string `json:"tracker"`
	// Pulls is the address a pull request's number is put behind to open it there, "" when unknown.
	Pulls  string            `json:"pulls"`
	Ticket *ticketStatusJSON `json:"ticket"`
	Proof  *proofStatusJSON  `json:"proof"`
}

type ticketStatusJSON struct {
	ID string `json:"id"`
	On string `json:"on"`
	// Title, and State (the tracker's word) with its Kind, are "" while the
	// tracker has not answered.
	Title string `json:"title"`
	State string `json:"state"`
	Kind  string `json:"kind"`
	// URL is the ticket's page, "" while kitt does not know it.
	URL string `json:"url"`
}

type proofStatusJSON struct {
	// Status is the last run's: pass, fail, running, or "" when the lane has only a sheet.
	Status string `json:"status"`
	// Stale: the code changed since the run.
	Stale bool `json:"stale"`
	Shots int  `json:"shots"`
	// Sheet is the version of the ticket's newest drawn proof sheet, 0 without
	// one; SheetOld says a proof ran after it was drawn.
	Sheet    int  `json:"sheet"`
	SheetOld bool `json:"sheet_old"`
}

// laneStatusOf is a lane with its ticket as the tracker has it (laneLinked).
func laneStatusOf(lane Lane, cfg RepoConfig, linked *linkedTicket) laneStatusJSON {
	out := laneStatusJSON{V: viewVersion, Repo: lane.Repo, Lane: lane.Name, Tracker: cmp.Or(cfg.Tracker.Kind, "github"), Pulls: pullsPage(lane.Main, cfg.Tracker.linear())}
	if !lane.Managed {
		return out
	}
	team := cfg.Tracker.linearTeam()
	if t := shownTicket(LaneView{Lane: lane, Linked: linked}, team); t != nil {
		out.Ticket = &ticketStatusJSON{ID: t.ID, On: t.On, URL: ticketPage(lane.Main, t, linked)}
		if ownTicket(lane.State) != nil {
			out.Ticket.Title = lane.State.Title
		}
		if linked.known() && linked.ID == t.ID {
			out.Ticket.Title = cmp.Or(linked.Title, out.Ticket.Title)
			out.Ticket.State, out.Ticket.Kind = strings.ToLower(linked.State.Name), linked.State.Kind
		}
	}
	var proof *ProofState
	if lane.State != nil {
		proof = lane.State.Proof
	}
	sheet := laneSheet(lane, team)
	if proof == nil && sheet == nil {
		return out
	}
	out.Proof = &proofStatusJSON{SheetOld: sheet.olderThan(proof)}
	if sheet != nil {
		out.Proof.Sheet = sheet.Version
	}
	if proof != nil {
		out.Proof.Status, out.Proof.Shots = proof.Status, proof.Shots
		out.Proof.Stale = proof.Status != "running" && treeOf(lane.Path) != proof.Tree
	}
	return out
}

// dbKey picks the variables that name a database by their name: a database
// word as one part of the key (SUPABASE, DATABASE, POSTGRES, PG, MYSQL, MONGO,
// REDIS, DB, ...) and an ending that holds an address (URL, URI, DSN, HOST).
// SUPABASE_URL, EXPO_PUBLIC_SUPABASE_URL, PLANNING_DATABASE_URL, MONGODB_URI,
// REDIS_URL, DB_HOST and PGHOST all match; DB_PASSWORD and DASHBOARD_URL do not.
var dbKey = regexp.MustCompile(`(?i)(^|_)(supabase|database|postgres|postgresql|pg|mysql|mariadb|mongo|mongodb|redis|valkey|db|turso|libsql|neon|planetscale|clickhouse|sqlite)([a-z0-9_]*_)?(url|uri|dsn|host|hostname)$`)

// dbSchemes are URL schemes that are a database whatever the variable is called.
var dbSchemes = map[string]bool{
	"postgres": true, "postgresql": true, "mysql": true, "mariadb": true,
	"mongodb": true, "mongodb+srv": true, "redis": true, "rediss": true, "valkey": true,
	"libsql": true, "clickhouse": true, "sqlserver": true, "mssql": true, "cockroachdb": true,
}

// dbTargets lists, per env file of the lane, which host each database variable
// points at, and the Supabase project ref when there is one: "<file>: KEY ->
// host (project ref)". Only the host and the ref are read out of a value;
// passwords, keys and paths never leave this function.
func dbTargets(lane Lane, cfg RepoConfig) []string {
	var files []string
	seen := map[string]bool{}
	add := func(rel string) {
		path := filepath.Join(lane.Path, filepath.FromSlash(rel))
		if !seen[path] {
			seen[path] = true
			files = append(files, path)
		}
	}
	for _, rel := range cfg.Link {
		add(rel)
	}
	for _, app := range cfg.Apps {
		for _, f := range app.EnvFiles {
			add(filepath.ToSlash(filepath.Join(app.Dir, f)))
		}
		if app.EnvOut != "" {
			add(filepath.ToSlash(filepath.Join(app.Dir, app.EnvOut)))
		}
	}

	var out []string
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(lane.Path, path)
		for _, hit := range dbTargetsIn(string(data)) {
			out = append(out, filepath.ToSlash(rel)+": "+hit)
		}
	}
	sort.Strings(out)
	return out
}

// dbTargetsIn reads KEY=value lines and describes each database address by
// host (and project ref) only: a variable whose name says database (dbKey), or
// any variable whose value has a database scheme (postgres://, mongodb+srv://, ...).
func dbTargetsIn(content string) []string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		named := dbKey.MatchString(key)
		if !named && !dbSchemes[schemeOf(value)] {
			continue
		}
		desc := describeDB(value)
		if desc == "" && named && hostKey(key) {
			desc = describeHost(value)
		}
		if addr := parseDBAddr(key, value); addr.Problem != "" {
			desc = "value not understood (" + addr.Problem + "), treated as not local"
		} else if desc != "" && len(addr.Hosts) > 1 && !strings.Contains(desc, "more hosts") {
			desc += " (the value names " + strings.Join(addr.Hosts[1:], ", ") + " too)"
		}
		if desc != "" {
			out = append(out, key+" -> "+desc)
		}
	}
	return out
}

func schemeOf(value string) string {
	scheme, _, ok := strings.Cut(value, "://")
	if !ok {
		return ""
	}
	return strings.ToLower(scheme)
}

func hostKey(key string) bool {
	k := strings.ToLower(key)
	return strings.HasSuffix(k, "host") || strings.HasSuffix(k, "hostname")
}

// bareHost is a host name with an optional port: what a DB_HOST or PGHOST holds.
var bareHost = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?$`)

// describeHost describes a bare host value (DB_HOST=db.example.com:5432).
func describeHost(value string) string {
	if !bareHost.MatchString(value) {
		return ""
	}
	host, _, _ := strings.Cut(value, ":")
	return describeHostname(host, "")
}

// describeDB is "host" or "host (project ref)" for a URL value, "file (local)"
// for a SQLite file, "" for what is not an address.
func describeDB(value string) string {
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "file:") || strings.HasPrefix(lower, "sqlite:") {
		return "file (local)"
	}
	// A replica set lists several hosts (mongodb://a:27017,b:27017/db): url.Parse
	// takes them as one, so the first one is described and the rest counted.
	more := 0
	if scheme := schemeOf(value); scheme != "" {
		rest := value[len(scheme)+3:]
		authority, _, _ := strings.Cut(rest, "/")
		if at := strings.LastIndex(authority, "@"); at >= 0 {
			authority = authority[at+1:]
		}
		if hosts := strings.Split(authority, ","); len(hosts) > 1 {
			more = len(hosts) - 1
			value = strings.Replace(value, authority, hosts[0], 1)
		}
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	desc := describeHostname(u.Hostname(), u.User.Username())
	if more > 0 {
		desc += fmt.Sprintf(" (+%d more hosts)", more)
	}
	return desc
}

// describeHostname adds what is known about a host: local, or the Supabase
// project ref, from the host (<ref>.supabase.co, db.<ref>.supabase.co) or from
// the pooler's user (postgres.<ref>).
func describeHostname(host, user string) string {
	switch host {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0", "host.docker.internal":
		return host + " (local)"
	}
	ref := ""
	if strings.HasSuffix(host, ".supabase.co") {
		ref = strings.TrimSuffix(host, ".supabase.co")
		ref = strings.TrimPrefix(ref, "db.")
	} else if strings.HasPrefix(user, "postgres.") {
		ref = strings.TrimPrefix(user, "postgres.")
	}
	if ref != "" && !strings.ContainsAny(ref, " /@:") {
		return host + " (project " + ref + ")"
	}
	return host
}
