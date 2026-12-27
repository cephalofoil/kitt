package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func offendersFor(local []string, key, value string) []HostedUse {
	return hostedOffenders("api", []EnvEntry{newEnvEntry(key, value, ".env", false)}, local)
}

func TestGuardRefusesDatabaseValuesItCannotProveLocal(t *testing.T) {
	for name, value := range map[string]string{
		"password with a bracket":    "postgres://u:pa[ss@db.abc.supabase.co:5432/postgres",
		"password with a space":      "postgres://u:pa ss@db.abc.supabase.co:5432/postgres",
		"password with a bad escape": "postgres://u:pa%zzss@db.abc.supabase.co:5432/postgres",
		"second host is hosted":      "postgres://127.0.0.1:5432,db.abc.supabase.co:5432/postgres",
		"query host override":        "postgres://u:p@127.0.0.1:5432/db?host=db.abc.supabase.co",
		"query hostaddr override":    "postgres://u:p@127.0.0.1:5432/db?hostaddr=203.0.113.9",
		"query service":              "postgres://u:p@127.0.0.1:5432/db?service=prod",
		"unparsable query":           "postgres://u:p@127.0.0.1:5432/db?host=%zz",
	} {
		if got := offendersFor(nil, "DATABASE_URL", value); len(got) != 1 {
			t.Errorf("%s: want one offender, got %+v", name, got)
		}
		if got := offendersFor(nil, "ANY_NAME", value); len(got) != 1 {
			t.Errorf("%s under a plain name (database scheme): want one offender, got %+v", name, got)
		}
	}
	for name, value := range map[string]string{
		"loopback":            "postgres://u:p@127.0.0.1:5432/db",
		"both hosts local":    "postgres://127.0.0.1:5432,localhost:5433/db",
		"query host local":    "postgres://u:p@127.0.0.1:5432/db?host=localhost",
		"unix socket in host": "postgres://u:p@127.0.0.1:5432/db?host=/var/run/postgresql",
	} {
		if got := offendersFor(nil, "DATABASE_URL", value); len(got) != 0 {
			t.Errorf("%s is local: %+v", name, got)
		}
	}
}

func TestGuardNamesAnUnreadableValueInTheRefusal(t *testing.T) {
	uses := offendersFor(nil, "DATABASE_URL", "postgres://u:pa[ss@127.0.0.1/db")
	msg := hostedRefusal(uses, nil).Error()
	if !strings.Contains(msg, "not understood") || strings.Contains(msg, "pa[ss") {
		t.Fatalf("refusal must say it could not read the value and never print it:\n%s", msg)
	}
}

func TestEveryRefusalAndStatusShowTheLocalList(t *testing.T) {
	lane := guardRepo(t, "[db]\nkind = \"supabase\"\nlocal = [\"box.lan\"]\n", "DATABASE_URL="+hostedURL+"\n")
	_, _, err := upApps(lane, []string{"api"}, true, false, false)
	if err == nil || !strings.Contains(err.Error(), "also counts as this machine: box.lan") {
		t.Fatalf("start refusal: %v", err)
	}
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Local: []string{"box.lan"}}, "")
	f := localFake()
	f.values = map[string]string{"DB_URL": "postgresql://u:p@db.abc.supabase.co/postgres"}
	for _, sub := range []string{"reset", "seed"} {
		cfg.DB.Seed = []string{"x"}
		_, err := runDB(sub, cfg, Lane{Repo: "r", Name: "a"}, f, nil, false)
		if err == nil || !strings.Contains(err.Error(), "box.lan") {
			t.Errorf("%s refusal lacks the local list: %v", sub, err)
		}
	}
	if status := strings.Join(dbFacts(cfg, Lane{}, localFake(), nil), "\n"); !strings.Contains(status, "local     also counts as this machine: box.lan") {
		t.Fatalf("db status:\n%s", status)
	}
}

func TestLocalListNamesExactHostsOnly(t *testing.T) {
	for _, entry := range []string{"*", "*.supabase.co", "db?", "[a-z]x"} {
		cfg := configFrom(t, "[db]\nkind = \"supabase\"\nlocal = [\""+entry+"\"]\n")
		if cfg.DBErr == nil || !strings.Contains(cfg.DBErr.Error(), entry) {
			t.Errorf("local entry %q must be a config error that names it: %v", entry, cfg.DBErr)
		}
	}
	if isLocalHost("db.abc.supabase.co", []string{"*"}) {
		t.Error("a wildcard entry must never match")
	}
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Local: []string{"postgres"}}, "")
	if err := dbTargetLocal(cfg, map[string]string{"DB_URL": "postgresql://u:p@postgres:5432/db"}); err != nil {
		t.Fatalf("a compose service named in local still resets: %v", err)
	}
}

func resetNothingRan(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "reset-ran")); err == nil {
		t.Fatal("the reset ran")
	}
}

func TestResetAndSeedNeedEveryAddressPositivelyLocal(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	for name, env := range map[string]map[string]string{
		"no address key":       {"ANON_KEY": "abc"},
		"unparsable DB_URL":    {"DB_URL": "postgres://u:pa[ss@127.0.0.1/db"},
		"first key local only": {"DB_URL": localDBURL, "API_URL": "https://abc.supabase.co"},
		"other url-valued key": {"DB_URL": localDBURL, "API_URL": "http://127.0.0.1:54321", "REPLICA_URL": "postgres://db.abc.supabase.co/x"},
		"multi-host":           {"DB_URL": "postgres://127.0.0.1,db.abc.supabase.co/x"},
		"query host override":  {"DB_URL": "postgres://127.0.0.1/x?host=db.abc.supabase.co"},
	} {
		f := localFake()
		f.values = env
		cfg := dbCfg(DBCfg{Kind: dbSupabase, Seed: []string{"x"}}, "")
		lane := Lane{Repo: "r", Name: "a"}
		if _, err := runDB("reset", cfg, lane, f, nil, true); err == nil {
			t.Errorf("%s: reset must refuse", name)
		}
		if got := mutating(f.calls); len(got) != 0 {
			t.Errorf("%s: nothing is dumped or reset: %v", name, got)
		}
		ran := false
		if _, err := runDB("seed", cfg, lane, f, func(dir, line string) error { ran = true; return nil }, false); err == nil || ran {
			t.Errorf("%s: seed must refuse without --hosted (err %v, ran %v)", name, err, ran)
		}
	}
}

func TestResetAndSeedRefuseWhenTheEnvCannotBeRead(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	f := localFake()
	f.envErr = errors.New("status output unreadable")
	cfg := dbCfg(DBCfg{Kind: dbSupabase, Seed: []string{"x"}}, "")
	if _, err := runDB("reset", cfg, Lane{Repo: "r", Name: "a"}, f, nil, false); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("reset: %v", err)
	}
	if got := mutating(f.calls); len(got) != 0 {
		t.Fatalf("reset ran: %v", got)
	}
	ran := false
	if _, err := runDB("seed", cfg, Lane{Repo: "r", Name: "a"}, f, func(dir, line string) error { ran = true; return nil }, true); err == nil || ran {
		t.Fatalf("seed: %v ran %v", err, ran)
	}
}

func TestCommandKindWithAFailingEnvLineNeverResets(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	db := DBCfg{Kind: dbCommand, Up: line(), Down: line(), Status: line(), Env: line("warn", "boom", "exit", "1"), Reset: line("write", "reset-ran", ""), Snapshot: new(bool)}
	cfg := dbCfg(db, "")
	lane := Lane{Repo: "r", Name: "a", Path: dir}
	d := commandDriver{dir: dir, cfg: db}
	if _, err := resetDB(cfg, lane, d, nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("a failing env line is the error: %v", err)
	}
	resetNothingRan(t, dir)
}

func TestCommandKindWithNoAddressKeyNeverResets(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	dir := t.TempDir()
	db := DBCfg{Kind: dbCommand, Up: line(), Down: line(), Status: line(), Env: line("print", "SECRET=x"), Reset: line("write", "reset-ran", ""), Snapshot: new(bool)}
	cfg := dbCfg(db, "")
	d := commandDriver{dir: dir, cfg: db}
	if _, err := resetDB(cfg, Lane{Repo: "r", Name: "a", Path: dir}, d, nil); err == nil || !strings.Contains(err.Error(), "no address") {
		t.Fatalf("no address, no reset: %v", err)
	}
	resetNothingRan(t, dir)
}

func TestStatusShowsAnUnreadableValueAsNotLocal(t *testing.T) {
	got := dbTargetsIn("DATABASE_URL=postgres://u:pa[ss@db.abc.supabase.co/x\n")
	if len(got) != 1 || !strings.Contains(got[0], "not understood") || strings.Contains(got[0], "pa[ss") {
		t.Fatalf("kitt status: %v", got)
	}
	target := dbTarget(DBCfg{}, map[string]string{"DB_URL": "postgres://u:pa[ss@127.0.0.1/x"})
	if !strings.HasPrefix(target, "hosted") || strings.Contains(target, "pa[ss") {
		t.Fatalf("kitt db status target: %q", target)
	}
}
