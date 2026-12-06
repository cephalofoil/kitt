package main

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The view model is the contract between kitt and every UI (docs/contract.md):
// testdata/view.golden.json pins its shape, and herdr-app/tests reads the same
// file, so the mod and kitt cannot drift apart unnoticed.
// go test -run TestViewContract -update rewrites it after a deliberate change.

var update = flag.Bool("update", false, "rewrite the golden files")

func contractInput() viewIn {
	lane := func(name, branch string, slot int) LaneView {
		return LaneView{Lane: Lane{Repo: "shop", Main: "/src/shop", Path: "/src/shop-lanes/" + name, Name: name, Branch: branch, Slot: slot, Managed: true}}
	}
	main := LaneView{Lane: Lane{Repo: "shop", Main: "/src/shop", Path: "/src/shop", Name: "main", Branch: "main", IsMain: true, Managed: true}}
	blocked := lane("412-checkout", "feat/412-checkout", 1)
	blocked.Agent = "blocked"
	blocked.Dirty = 2
	blocked.Ahead = 3
	blocked.Touched = []string{"web", "api"}
	blocked.Up = []string{"web", "api"}
	blocked.InEmulator = true
	blocked.PR = &PR{Number: 77, Title: "Checkout", State: "OPEN", Checks: "fail", Branch: "feat/412-checkout"}
	working := lane("415-search", "feat/415-search", 2)
	working.Agent = "working"
	working.PR = &PR{Number: 78, Title: "Search", State: "OPEN", Draft: true, Branch: "feat/415-search"}
	working.OnPhone = true
	stray := LaneView{Lane: Lane{Repo: "shop", Main: "/src/shop", Path: "/src/shop-old", Name: "shop-old", Branch: "spike"}}
	openings := []opening{{label: "a blank agent", hint: "an agent in the lane", args: []string{"open", "x", "--agent"}}}
	return viewIn{
		Lanes: []laneIn{
			{View: main, Usual: "claude"},
			{View: blocked, Openings: openings, Usual: "claude"},
			{View: working, Openings: openings, Usual: "claude"},
			{View: stray},
		},
		PRs:      []prRow{{Repo: "shop", PR: &PR{Number: 80, Title: "Bump deps", State: "OPEN", Checks: "pass", Branch: "deps/bump"}}},
		Repos:    []string{"shop"},
		Phone:    &HeaderPhone{State: "connected", Lane: "415-search", Text: "connected", Tone: toneGood},
		Kinds:    []string{"claude", "codex"},
		Ready:    true,
		Interval: 3,
		Status:   StatusLine{Text: "", Tone: toneFg},
		Sources:  []Source{{Name: "github", OK: true}},
	}
}

func TestViewContract(t *testing.T) {
	v := buildView(contractInput())
	if v.V != viewVersion {
		t.Fatalf("v = %d, want %d", v.V, viewVersion)
	}
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join("testdata", "view.golden.json")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (go test -run TestViewContract -update writes it)", err)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != string(got) {
		t.Errorf("the view model changed; if on purpose: go test -run TestViewContract -update, and note it in docs/contract.md\n%s", got)
	}
}

func TestViewRowsAndActions(t *testing.T) {
	v := buildView(contractInput())
	rows := map[string]Row{}
	for _, s := range v.Sections {
		for _, r := range s.Rows {
			rows[r.ID] = r
		}
	}
	blocked, ok := rows["lane:shop/412-checkout"]
	if !ok {
		t.Fatalf("no row for the blocked lane; rows: %v", keysOf(rows))
	}
	if !blocked.Attention || v.Header.NeedsMe != 1 {
		t.Errorf("a blocked agent needs you: attention %v, needs_me %d", blocked.Attention, v.Header.NeedsMe)
	}
	ids := map[string]Action{}
	for _, a := range blocked.Menu.Actions {
		ids[a.ID] = a
	}
	if rm := ids["remove"]; rm.Confirm == "" || !rm.Danger {
		t.Errorf("remove asks first and is marked dangerous: %+v", rm)
	}
	if _, ok := ids["open:0:codex"]; !ok {
		t.Errorf("an opening that starts an agent comes once per kind; ids: %v", keysOf(ids))
	}
	if mainRow := rows["lane:shop/main"]; mainRow.ID != "" {
		for _, a := range mainRow.Menu.Actions {
			if a.ID == "remove" && a.Enabled {
				t.Error("the main checkout cannot be removed")
			}
		}
	}
	if _, ok := rows["pr:shop#80"]; !ok {
		t.Errorf("an open PR without a lane is a row; rows: %v", keysOf(rows))
	}
	if _, ok := rows["worktree:shop/shop-old"]; ok {
		t.Error("a worktree that is no lane is hidden unless all are shown")
	}
}

func keysOf[T any](m map[string]T) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestSetTOMLKeyKeepsComments(t *testing.T) {
	text := "# shop\nname = \"shop\" # the repo\nbase = \"main\"\n\n[agent]\n# which agent\nkind = \"claude\"\n"
	out, err := setTOMLKey(text, "", "base", `"develop"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "# shop\n") || !strings.Contains(out, "# which agent") || !strings.Contains(out, `base = "develop"`) {
		t.Errorf("set changed more than the key:\n%s", out)
	}
	out, err = setTOMLKey(out, "agent", "prompt", `"go"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "kind = \"claude\"\nprompt = \"go\"") {
		t.Errorf("a new key goes at the end of its table:\n%s", out)
	}
	out, err = setTOMLKey(out, "proof", "wait_ms", "9000")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "\n[proof]\nwait_ms = 9000\n") {
		t.Errorf("a key of a missing table makes the table:\n%s", out)
	}
	out = unsetTOMLKey(out, "agent", "prompt")
	if strings.Contains(out, "prompt") {
		t.Errorf("unset leaves the key:\n%s", out)
	}
	crlf, err := setTOMLKey("name = \"a\"\r\n", "", "base", `"b"`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(crlf, "\r\n") != 2 {
		t.Errorf("a CRLF file stays CRLF: %q", crlf)
	}
}

func TestSetTOMLKeyMultiLineArray(t *testing.T) {
	text := "link = [\n  \"a\",\n  \"b\",\n]\nbase = \"main\"\n"
	out, err := setTOMLKey(text, "", "link", `["c"]`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "link = [\"c\"]\nbase = \"main\"\n" {
		t.Errorf("a multi-line value is replaced whole:\n%q", out)
	}
}
