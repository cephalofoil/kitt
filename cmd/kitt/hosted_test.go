package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func noHerdr(t *testing.T) {
	t.Helper()
	oldPicked, oldUsing := herdrPicked, herdrUsing
	herdrPicked, herdrUsing = true, nil
	t.Cleanup(func() { herdrPicked, herdrUsing = oldPicked, oldUsing })
}

const hostedURL = "postgresql://u:p@db.abcdefgh.supabase.co:5432/postgres"

// guardRepo is a registered git repo with a kitt.toml and an api app whose .env points at a hosted database.
func guardRepo(t *testing.T, extra string, env string) Lane {
	t.Helper()
	noHerdr(t)
	useFake(t, localFake())
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	toml := "name = \"example-app\"\nbase = \"main\"\n" + extra + "[[app]]\nname = \"api\"\nkind = \"backend\"\ndir = \".\"\nport = 8000\ndev = \"serve\"\nenv_files = [\".env\"]\n"
	for file, content := range map[string]string{"kitt.toml": toml, ".env": env} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "kitt.toml"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Skip("git:", err, string(out))
		}
	}
	resolved, _ := filepath.EvalSymlinks(dir)
	if err := saveGlobal(Global{Repos: []RepoRef{{Name: "example-app", Path: resolved}}}); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Getwd()
	if err := os.Chdir(resolved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
	lane, err := findLane("")
	if err != nil {
		t.Fatal(err)
	}
	lane.Managed = true
	return lane
}

const (
	dbSection   = "[db]\nkind = \"supabase\"\n"
	hostedEnvTx = "DATABASE_URL=" + hostedURL + "\nPLAIN=1\n"
)

func TestIsLocalHost(t *testing.T) {
	local := []string{"postgres", "db.dev.example.com"}
	for host, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "::1": true, "postgres": true, "db.dev.example.com": true,
		"db.abcdefgh.supabase.co": false, "aws-0-eu.pooler.supabase.com": false, "db.example.com": false, "": false,
	} {
		if got := isLocalHost(host, local); got != want {
			t.Errorf("isLocalHost(%q) = %v, want %v", host, got, want)
		}
	}
	if isLocalHost("postgres", nil) {
		t.Error("a compose service name is local only when [db] local says so")
	}
}

func TestHostedOffenders(t *testing.T) {
	entries := []EnvEntry{
		{Key: "DATABASE_URL", Value: "postgresql://postgres:pw@127.0.0.1:54322/postgres", Host: "127.0.0.1", Source: "lane"},
		{Key: "CACHE_URL", Value: "redis://cache:6379", Host: "cache", Source: ".env"},
		{Key: "SUPABASE_URL", Value: "https://abcdefgh.supabase.co", Host: "abcdefgh.supabase.co", Source: "apps/api/.env.local", Linked: true},
		{Key: "POOL_URL", Value: "postgresql://postgres.zzzzzzzz:pw@aws-0-eu.pooler.supabase.com:6543/postgres", Host: "aws-0-eu.pooler.supabase.com", Source: ".env"},
		{Key: "REPORT_DB_URL", Value: "postgresql://x@db.example.com/x", Host: "db.example.com", Source: ".env"},
		{Key: "PLAIN", Value: "1"},
	}
	got := hostedOffenders("api", entries, []string{"cache"})
	want := []HostedUse{
		{App: "api", Key: "POOL_URL", Host: "aws-0-eu.pooler.supabase.com", Ref: "zzzzzzzz", Source: ".env"},
		{App: "api", Key: "REPORT_DB_URL", Host: "db.example.com", Source: ".env"},
		{App: "api", Key: "SUPABASE_URL", Host: "abcdefgh.supabase.co", Ref: "abcdefgh", Source: "apps/api/.env.local", Linked: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestHostedLinkedValueOverriddenByLaneIsLocal(t *testing.T) {
	read := func(rel string) (string, bool) {
		return "DATABASE_URL=" + hostedURL + "\nOTHER_DB_URL=" + hostedURL + "\n", rel == "apps/api/.env.local"
	}
	cfg := RepoConfig{Link: []string{"apps/api/.env.local"}, DB: &DBCfg{Kind: dbSupabase},
		Apps: []App{{Name: "api", Dir: "apps/api", Env: map[string]string{"DATABASE_URL": "postgresql://postgres:pw@127.0.0.1:54322/postgres"}}}}
	uses := hostedOffenders("api", effectiveEnv(cfg, cfg.Apps[0], Lane{}, read), nil)
	if len(uses) != 1 || uses[0].Key != "OTHER_DB_URL" || !uses[0].Linked {
		t.Fatalf("the lane's DATABASE_URL replaces the linked one; the other stays an offender: %+v", uses)
	}
}

func TestUpRefusesAHostedDatabaseAndNamesEveryOffender(t *testing.T) {
	lane := guardRepo(t, dbSection, hostedEnvTx+"SUPABASE_URL=https://abcdefgh.supabase.co\n")
	_, _, err := upApps(lane, []string{"api"}, true, false, false)
	if err == nil {
		t.Fatal("up must refuse a hosted database without --hosted")
	}
	msg := err.Error()
	for _, want := range []string{"api", "DATABASE_URL", "SUPABASE_URL", ".env", "db.abcdefgh.supabase.co (project abcdefgh)", "{db:KEY}", "--hosted"} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "PLAIN") || strings.Contains(msg, "u:p@") {
		t.Errorf("refusal names a variable that is no database, or a password:\n%s", msg)
	}
	if n := strings.Count(msg, "\n  api"); n != 2 {
		t.Errorf("one line per offender, got %d:\n%s", n, msg)
	}
	if lines, _, err := upApps(lane, []string{"api"}, true, false, true); err != nil || len(lines) != 1 {
		t.Fatalf("--hosted lets it start: %v %v", lines, err)
	}
}

func TestGuardMarksLinkedFilesFromTheMainCheckout(t *testing.T) {
	err := hostedRefusal([]HostedUse{{App: "mobile", Key: "EXPO_PUBLIC_SUPABASE_URL", Host: "abcdefgh.supabase.co", Ref: "abcdefgh", Source: "apps/mobile/.env.local", Linked: true}}, nil)
	if !strings.Contains(err.Error(), "apps/mobile/.env.local (linked from the main checkout)") {
		t.Fatal(err)
	}
}

func TestNoGuardWithoutDBSection(t *testing.T) {
	lane := guardRepo(t, "", hostedEnvTx)
	lines, _, err := upApps(lane, []string{"api"}, true, false, false)
	if err != nil || len(lines) != 1 {
		t.Fatalf("a repo without [db] behaves as before: %v %v", lines, err)
	}
	if uses, err := hostedCheck(lane, nil, false); err != nil || uses != nil {
		t.Fatalf("hostedCheck without [db]: %v %v", uses, err)
	}
}

func TestLocalPatternsLetAPrivateHostThrough(t *testing.T) {
	env := "DATABASE_URL=postgresql://u:p@postgres:5432/app\n"
	lane := guardRepo(t, dbSection, env)
	if _, _, err := upApps(lane, []string{"api"}, true, false, false); err == nil {
		t.Fatal("a compose service name is not local until [db] local says so")
	}
	lane = guardRepo(t, "[db]\nkind = \"supabase\"\nlocal = [\"postgres\"]\n", env)
	if _, _, err := upApps(lane, []string{"api"}, true, false, false); err != nil {
		t.Fatalf("local = [postgres]: %v", err)
	}
}

func TestHostedEnvMergedOnlyWithHostedFlag(t *testing.T) {
	section := "[db]\nkind = \"supabase\"\n[db.hosted_env]\nPGOPTIONS = \"-c default_transaction_read_only=on\"\n"
	lane := guardRepo(t, section, hostedEnvTx)
	with, _, err := upApps(lane, []string{"api"}, true, false, true)
	if err != nil || !strings.Contains(with[0], "PGOPTIONS=") {
		t.Fatalf("with --hosted: %v %v", with, err)
	}
	local := guardRepo(t, section, "DATABASE_URL=postgresql://u:p@127.0.0.1:5432/x\n")
	got, _, err := upApps(local, []string{"api"}, true, false, true)
	if err != nil || strings.Contains(got[0], "PGOPTIONS=") {
		t.Fatalf("--hosted over a local database adds nothing: %v %v", got, err)
	}
	got, _, _ = upApps(local, []string{"api"}, true, false, false)
	if strings.Contains(got[0], "PGOPTIONS=") {
		t.Fatalf("without --hosted: %v", got)
	}
}

func TestHostedStateSetShownAndCleared(t *testing.T) {
	lane := guardRepo(t, dbSection, hostedEnvTx)
	uses, err := guardHosted(lane, loadRepoConfig(lane.Main, lane.Path), loadRepoConfig(lane.Main, lane.Path).Apps, true)
	if err != nil || len(uses) != 1 {
		t.Fatalf("%v %v", uses, err)
	}
	setHosted(lane, []string{"api"}, uses)
	st := loadState().Lanes[lane.key()]
	if st == nil || st.Hosted == nil || st.Hosted.Uses[0].Key != "DATABASE_URL" {
		t.Fatalf("state %+v", st)
	}
	line := hostedLine(st.Hosted)
	if !strings.HasPrefix(line, "hosted    ") || !strings.Contains(line, "api DATABASE_URL -> db.abcdefgh.supabase.co (project abcdefgh)") {
		t.Fatalf("line %q", line)
	}
	if mark := hostedMark(LaneView{State: st}); mark == "" {
		t.Fatal("the dashboard row shows a hosted marker")
	}
	// kitt down clears it.
	down(lane)
	if st := loadState().Lanes[lane.key()]; st != nil && st.Hosted != nil {
		t.Fatal("kitt down clears the hosted state")
	}
	// so does the next start without --hosted.
	setHosted(lane, []string{"api"}, uses)
	setHosted(lane, []string{"api"}, nil)
	if st := loadState().Lanes[lane.key()]; st != nil && st.Hosted != nil {
		t.Fatal("a start without --hosted clears it")
	}
	if hostedMark(LaneView{}) != "" {
		t.Fatal("no marker without the state")
	}
}

func TestDBStatusAndKittStatusPrintHostedFirst(t *testing.T) {
	cfg, lane := dbRepo()
	lane.State = &LaneState{Hosted: &HostedState{Uses: []HostedUse{{App: "api", Key: "DATABASE_URL", Host: "db.abcdefgh.supabase.co", Ref: "abcdefgh"}}}}
	f := &fakeDB{upNow: false}
	got := dbStatusLines(cfg, lane, f, nil)
	if !strings.HasPrefix(got[0], "hosted    ") || got[1] != "kind      supabase" {
		t.Fatalf("%v", got)
	}
}

func TestProofBeginRefusesAndStampsHosted(t *testing.T) {
	lane := guardRepo(t, dbSection, hostedEnvTx)
	if err := proofBegin(lane, map[string]string{"no-emulator": "true"}); err == nil || !strings.Contains(err.Error(), "--hosted") {
		t.Fatalf("proof begin without --hosted: %v", err)
	}
	if st := loadState().Lanes[lane.key()]; st != nil && st.Proof != nil {
		t.Fatal("a refused proof leaves no proof behind")
	}
	if err := proofBegin(lane, map[string]string{"no-emulator": "true", "hosted": "true"}); err != nil {
		t.Fatal(err)
	}
	proof := loadState().Lanes[lane.key()].Proof
	if len(proof.Hosted) != 1 || proof.Hosted[0].Host != "db.abcdefgh.supabase.co" {
		t.Fatalf("stamp %+v", proof.Hosted)
	}
	proof.Status = "pass"
	page, err := proofPage(lane, *proof)
	if err != nil {
		t.Fatal(err)
	}
	html, _ := os.ReadFile(page)
	if !strings.Contains(string(html), "hosted database: db.abcdefgh.supabase.co (abcdefgh)") {
		t.Fatalf("page lacks the stamp:\n%s", html)
	}

	clean := guardRepo(t, dbSection, "DATABASE_URL=postgresql://u:p@127.0.0.1:5432/x\n")
	if err := proofBegin(clean, map[string]string{"no-emulator": "true", "hosted": "true"}); err != nil {
		t.Fatal(err)
	}
	cp := loadState().Lanes[clean.key()].Proof
	cp.Status = "pass"
	page, _ = proofPage(clean, *cp)
	html, _ = os.ReadFile(page)
	if len(cp.Hosted) != 0 || strings.Contains(string(html), "hosted database") {
		t.Fatal("a proof over a local database carries no stamp")
	}
}

func TestClaimFocusAndPhoneGoThroughTheGuard(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh lines")
	}
	lane := guardRepo(t, dbSection, hostedEnvTx)
	if err := cmdClaim(nil); err == nil || !strings.Contains(err.Error(), "--hosted") {
		t.Fatalf("claim: %v", err)
	}
	if _, err := focus(lane, "", focusOpts{Servers: true}); err == nil || !strings.Contains(err.Error(), "--hosted") {
		t.Fatalf("focus: %v", err)
	}
	if _, err := focus(lane, "", focusOpts{Servers: false}); err != nil {
		t.Fatalf("focus --no-up starts nothing and is not guarded: %v", err)
	}
	if err := cmdFocus([]string{"--no-up"}); err != nil {
		t.Fatalf("cmdFocus --no-up: %v", err)
	}
	if err := cmdFocus(nil); err == nil || !strings.Contains(err.Error(), "--hosted") {
		t.Fatalf("cmdFocus: %v", err)
	}
	if err := cmdClaim([]string{"--hosted"}); err == nil || strings.Contains(err.Error(), "--hosted") {
		t.Fatalf("claim --hosted passes the guard: %v", err)
	}
}

func TestPhoneGoesThroughTheGuard(t *testing.T) {
	noHerdr(t)
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	toml := "[db]\nkind = \"supabase\"\n[[app]]\nname = \"mobile\"\nkind = \"expo\"\ndir = \".\"\nport = 8081\ndev = \"expo start --port {port}\"\nenv_files = [\".env\"]\n"
	_ = os.WriteFile(filepath.Join(dir, "kitt.toml"), []byte(toml), 0o644)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("EXPO_PUBLIC_SUPABASE_URL=https://abcdefgh.supabase.co\n"), 0o644)
	lane := Lane{Name: "m", Path: dir, Main: dir, Managed: true, IsMain: true}
	if _, err := phone(lane, "192.0.2.10", true, false); err == nil || !strings.Contains(err.Error(), "--hosted") {
		t.Fatalf("phone: %v", err)
	}
	if _, err := phone(lane, "192.0.2.10", true, true); err != nil {
		t.Fatalf("phone --hosted: %v", err)
	}
}

func TestDBSeedRefusesAHostedTarget(t *testing.T) {
	f := &fakeDB{upNow: true, values: map[string]string{"DB_URL": "postgresql://app:pw@db.prod.example.com:5432/app"}}
	cfg := RepoConfig{DB: &DBCfg{Kind: dbCommand, Seed: []string{"load"}}}
	lane := Lane{Name: "one", Path: "/lane"}
	var ran []string
	_, err := runDB("seed", cfg, lane, f, fixedRun("", &ran), false)
	if err == nil || !strings.Contains(err.Error(), "db.prod.example.com") || !strings.Contains(err.Error(), "--hosted") || len(ran) != 0 {
		t.Fatalf("err %v ran %v", err, ran)
	}
	if _, err := runDB("seed", cfg, lane, f, fixedRun("", &ran), true); err != nil || len(ran) != 1 {
		t.Fatalf("--hosted: %v ran %v", err, ran)
	}
	cfg.DB.Local = []string{"db.prod.example.com"}
	ran = nil
	if _, err := runDB("seed", cfg, lane, f, fixedRun("", &ran), false); err != nil || len(ran) != 1 {
		t.Fatalf("local pattern: %v", err)
	}
	// With no DB_URL the target is API_URL.
	f.values = map[string]string{"API_URL": "https://abcdefgh.supabase.co"}
	cfg.DB.Local = nil
	if _, err := runDB("seed", cfg, lane, f, fixedRun("", &ran), false); err == nil || !strings.Contains(err.Error(), "project abcdefgh") {
		t.Fatalf("API_URL target: %v", err)
	}
}

func hostedApps(t *testing.T, lane Lane) []string {
	t.Helper()
	var apps []string
	if st := loadState().Lanes[lane.key()]; st != nil && st.Hosted != nil {
		for _, u := range st.Hosted.Uses {
			apps = append(apps, u.App)
		}
	}
	return apps
}

const mobileApp = "[[app]]\nname = \"mobile\"\nkind = \"backend\"\ndir = \".\"\nport = 8081\ndev = \"metro\"\n"

// The record is kept per app: a start changes only the entries of the apps it starts.
func TestHostedStateIsPerApp(t *testing.T) {
	lane := guardRepo(t, dbSection+mobileApp, hostedEnvTx)
	if _, _, err := upApps(lane, []string{"api"}, false, false, true); err != nil {
		t.Fatal(err)
	}
	if got := hostedApps(t, lane); !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("after up api --hosted: %v", got)
	}
	if _, _, err := upApps(lane, []string{"mobile"}, false, false, false); err != nil {
		t.Fatal(err)
	}
	if got := hostedApps(t, lane); !reflect.DeepEqual(got, []string{"api"}) {
		t.Fatalf("starting mobile local must not clear api's record: %v", got)
	}
	// api started again without a hosted database drops its own entry.
	if err := os.WriteFile(filepath.Join(lane.Path, ".env"), []byte("DATABASE_URL=postgresql://u:p@127.0.0.1:5432/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := upApps(lane, []string{"api"}, false, false, false); err != nil {
		t.Fatal(err)
	}
	if got := hostedApps(t, lane); len(got) != 0 {
		t.Fatalf("api started local: %v", got)
	}
}

func TestDownClearsOnlyTheAppsItStops(t *testing.T) {
	lane := guardRepo(t, dbSection+mobileApp+"[[app]]\nname = \"shared\"\nkind = \"backend\"\ndir = \".\"\nport = 9000\nshared = true\ndev = \"x\"\n", hostedEnvTx)
	setHosted(lane, []string{"api", "mobile", "shared"}, []HostedUse{
		{App: "api", Key: "DATABASE_URL", Host: "h"}, {App: "mobile", Key: "K", Host: "h"}, {App: "shared", Key: "K", Host: "h"}})
	down(lane)
	if got := hostedApps(t, lane); !reflect.DeepEqual(got, []string{"shared"}) {
		t.Fatalf("down stops the lane's own apps, not the shared one: %v", got)
	}
}

func TestLsJSONCarriesHosted(t *testing.T) {
	lane := guardRepo(t, dbSection, hostedEnvTx)
	setHosted(lane, []string{"api"}, []HostedUse{{App: "api", Key: "DATABASE_URL", Host: "db.abcdefgh.supabase.co", Ref: "abcdefgh"}})
	out := captureStdout(t, func() {
		if err := cmdLs([]string{"--json"}); err != nil {
			t.Fatal(err)
		}
	})
	var rows []struct {
		Name   string
		Hosted *HostedState
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	found := false
	for _, r := range rows {
		if r.Hosted != nil && len(r.Hosted.Uses) == 1 && r.Hosted.Uses[0].Host == "db.abcdefgh.supabase.co" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no Hosted in %s", out)
	}
}

// The herdr app's lane row is JS: its hostedMark is run as written in main.js.
func TestHerdrAppRowShowsHostedMark(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "herdr-app", "mods", "kitt", "main.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "function hostedMark(")
	if start < 0 {
		t.Fatal("main.js has no hostedMark")
	}
	end := strings.Index(text[start:], "\n}\n")
	fn := text[start : start+end+3]
	script := fn + `
const a = hostedMark({ Hosted: { uses: [{ app: "api" }], Uses: [{ App: "api" }] } });
const b = hostedMark({ Hosted: null });
const c = hostedMark({});
console.log(JSON.stringify([a, b, c]));`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != `["hosted","",""]` {
		t.Fatalf("hostedMark: %s", out)
	}
	if !strings.Contains(text, "hostedMark(lane)") {
		t.Fatal("the lane row does not draw it")
	}
}
