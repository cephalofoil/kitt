package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func TestBareSemicolon(t *testing.T) {
	for line, want := range map[string]bool{
		`echo a; echo b`:                true,
		`echo a;echo b`:                 true,
		`echo "a"; echo "b"`:            true,
		`node -e 'a; b'`:                true, // cmd knows no single quotes
		`echo a && echo b`:              false,
		`echo "a; b"`:                   false,
		`bun exec "echo \"a\"; echo b"`: false,
		`bun exec "echo \"a\""; echo b`: true,
		`dir "C:\\some dir\\"; echo b`:  true,
		``:                              false,
	} {
		if got := bareSemicolon(line); got != want {
			t.Errorf("%s: %v, want %v", line, got, want)
		}
	}
}

func TestSemicolonWarningIsForWindows(t *testing.T) {
	got := semicolonWarning("windows", "echo a; echo b")
	for _, part := range []string{"`echo a; echo b`", "&& (stop at a failure)", "& (go on anyway)"} {
		if !strings.Contains(got, part) {
			t.Errorf("%q lacks %q", got, part)
		}
	}
	if got := semicolonWarning("linux", "echo a; echo b"); got != "" {
		t.Errorf("sh separates at a `;`: %q", got)
	}
}

// Every way a line runs names it, once and as written, and runs it all the same.
func TestLinesWithASemicolonAreNamed(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	useFake(t, secretFake())
	lane := Lane{Repo: "r", Name: "one", Path: t.TempDir()}
	cfg := func(line string) RepoConfig {
		app := App{Name: "a", Dir: ".", Stop: line, Fingerprint: line}
		return RepoConfig{DB: &DBCfg{Kind: dbCommand, Seed: []string{line}, Check: []string{line}},
			Checks: []string{line}, Test: TestCfg{Unit: []string{line}}, Apps: []App{app}}
	}
	driver := func(line string) commandDriver {
		return commandDriver{dir: lane.Path, cfg: DBCfg{Up: line, Env: line}}
	}
	for name, run := range map[string]func(line string){
		"check":       func(l string) { check(lane, true, "", true) },
		"test":        func(l string) { _ = runTests(&bytes.Buffer{}, lane, cfg(l), "unit") },
		"stop":        func(l string) { c := cfg(l); stopApps(lane, c, c.Apps, false) },
		"setup":       func(l string) { runSetup(lane.Path, l, l, func(s string) string { return s }) },
		"journey":     func(l string) { _, _ = runJourney(&bytes.Buffer{}, lane, cfg(l), Journey{Run: l}) },
		"fingerprint": func(l string) { c := cfg(l); _, _ = fingerprintIn(c, c.Apps[0], lane, "android") },
		"db up":       func(l string) { _ = driver(l).up() },
		"db env":      func(l string) { _, _ = driver(l).env() },
		"doctor":      func(l string) { repoCheck(cfg(l), lane, doctorEnvNow, DoctorCheckCfg{Name: "x", Run: l}) },
		"db seed": func(l string) {
			_, _ = runDB("seed", cfg(l), lane, dbDriverFor(DBCfg{}, lane), runCheckLine, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			line := "echo " + name + "; echo {db:SECRET}"
			if name == "check" {
				writeToml(t, lane.Path, "checks = ['"+line+"', '"+line+"']\n[db]\nkind = \"supabase\"\n")
			}
			out := captureBoth(t, func() { run(line) })
			want := 0
			if runtime.GOOS == "windows" {
				want = 1
			}
			if got := strings.Count(out, "kitt.toml line `"+line+"`"); got != want {
				t.Errorf("named %d times, want %d:\n%s", got, want, out)
			}
		})
	}
}
