package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

const everySection = `
name = "app"
base = "main"
lanes = "../app-lanes"
branch_prefix = "feat/"
link = [".env"]
setup = ["make hooks"]
checks = ["make lint BASE={base}"]

[tracker]
kind = "linear"
team = "ENG"
ready = "Ready"
started = "Doing"
status = false

[agent]
kind = "opencode"
rules = "docs/rules.md"

[device]
port = 9090

[proof]
mode = "off"
guide = "docs/proof.md"
wait_ms = 100
prune = true
[proof.sheet]
logo = false
[proof.sheet.colors]
accent = "#123456"

[db]
kind = "command"
up = "make db"
down = "make db-stop"
status = "make db-ok"
snapshot = false
[db.hosted_env]
PGOPTIONS = "-c x=y"

[test]
unit = ["go test ./..."]

[ship]
title = "{ticket}: {title}"
body = """
Closes {ticket}

"quoted" \\ {checks}
"""

[cloud]
install = ["docker pull postgres:17"]
start = ["docker compose up -d"]
ready = ["curl -fsS http://localhost:8000/health"]
stop = ["docker compose down"]
stack_wait = "15m"
checks_wait = "1h30m"

[[doctor.check]]
name = "tool"
run = "tool --version"

[[journey]]
name = "login"
run = "make login"
[journey.env]
A = "1"

[[app]]
name = "mobile"
kind = "expo"
dir = "."
port = 8081
own = "touched"
phone = "shared"
scheme = "mine"
cloud_dev = "bunx expo start --web --port {port}"
[app.env]
API = "http://localhost:{port:mobile}"
`

// `kitt init` writes the whole file anew: what it does not ask about must come
// out as it went in, or a second run would delete it.
func TestRenderConfigKeepsEverySection(t *testing.T) {
	var before, after RepoConfig
	if meta, err := toml.Decode(everySection, &before); err != nil || len(meta.Undecoded()) > 0 {
		t.Fatal(err, meta.Undecoded())
	}
	text := renderConfig(before)
	meta, err := toml.Decode(text, &after)
	if err != nil || len(meta.Undecoded()) > 0 {
		t.Fatalf("%v %v\n%s", err, meta.Undecoded(), text)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("not the same config\nbefore %+v\nafter  %+v\n%s", before, after, text)
	}
}

func TestRenderConfigLeavesDefaultsOut(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.json"), []byte(`{"expo":{"slug":"s","android":{"package":"a.b"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KITT_HOME", t.TempDir())
	writeToml(t, root, "[[app]]\nname = \"m\"\nkind = \"expo\"\ndir = \".\"\nport = 8081\n")
	text := renderConfig(loadRepoConfig(root, ""))
	for _, unwanted := range []string{"[tracker]", "[agent]", "[proof]", "[db]", "[test]", "[ship]", "[device]", "[doctor]", "[cloud]", "[[journey]]", "cloud_dev =", "scheme =", "package ="} {
		if strings.Contains(text, "\n"+unwanted) {
			t.Errorf("%s was written, though the repo did not set it:\n%s", unwanted, text)
		}
	}
}

func TestFileIssues(t *testing.T) {
	if got := fileIssues(everySection); len(got) != 0 {
		t.Fatalf("a good file has issues: %+v", got)
	}
	got := fileIssues("[agent]\nrule = \"x\"\n[[app]]\nname = \"a\"\ncheck = []\n[[app]]\nname = \"b\"\ncheck = []\n[tracker]\nteem = \"x\"\n")
	if len(got) != 2 || got[0].Key != "agent.rule" || got[1].Key != "app.check" {
		t.Fatalf("got %+v", got)
	}
	got = fileIssues("[[app]]\nport = \"3000\"\n")
	if len(got) != 1 || got[0].Severity != "error" {
		t.Fatalf("a wrong type: %+v", got)
	}
}

// The setup skill's reference is what an agent writes a kitt.toml from: every
// key in its examples has to be one kitt knows.
func TestSetupReferenceIsValid(t *testing.T) {
	data, err := os.ReadFile("../../plugin/skills/setup/kitt-toml.md")
	if err != nil {
		t.Fatal(err)
	}
	blocks := fenced.FindAllStringSubmatch(strings.ReplaceAll(string(data), "\r\n", "\n"), -1)
	if len(blocks) < 2 {
		t.Fatalf("%d toml blocks", len(blocks))
	}
	for _, block := range blocks {
		var cfg RepoConfig
		meta, err := toml.Decode(block[1], &cfg)
		if err != nil || len(meta.Undecoded()) > 0 {
			t.Fatalf("%v %v in\n%s", err, meta.Undecoded(), block[1])
		}
		for _, err := range []error{checkDB(cfg.DB, meta), checkTracker(&cfg.Tracker, meta), checkJourneys(cfg.Journeys, meta), checkProofMode(cfg.Proof.Mode)} {
			if err != nil {
				t.Fatalf("%v in\n%s", err, block[1])
			}
		}
	}
}

func TestNoAppIsOnlyAnIssueWithoutChecks(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  RepoConfig
		want int
	}{
		{"neither apps nor checks", RepoConfig{}, 1},
		{"only checks", RepoConfig{Checks: []string{"go test ./..."}}, 0},
		{"only an app", RepoConfig{Apps: []App{{Name: "web", Port: 3000}}}, 0},
	} {
		if got := configIssues(c.cfg); len(got) != c.want {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}
