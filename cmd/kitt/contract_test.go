package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	blocked.State = &LaneState{Issue: 412, Title: "Checkout in one step"}
	working := lane("415-search", "feat/415-search", 2)
	working.Agent = "working"
	working.PR = &PR{Number: 78, Title: "Search", State: "OPEN", Draft: true, Branch: "feat/415-search"}
	working.OnPhone = true
	working.State = &LaneState{Issue: 415, Title: "Search as you type"}
	shipped := lane("409-cart", "feat/409-cart", 3)
	shipped.Agent = "idle"
	shipped.PR = &PR{Number: 70, Title: "Cart", State: "MERGED", Branch: "feat/409-cart"}
	shipped.State = &LaneState{Issue: 409, Title: "A cart that remembers"}
	ticket := LaneView{Lane: Lane{Repo: "app", Main: "/src/app", Path: "/src/app-lanes/eng-12", Name: "eng-12", Branch: "eng-12-login", Slot: 1, Managed: true}}
	ticket.Ahead = 2
	ticket.State = &LaneState{Ticket: "ENG-12", Title: "Login with a passkey"}
	// A Linear lane made from a pull request: its branch names the ticket, and the ticket has a sheet.
	ran := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	fromPR := LaneView{Lane: Lane{Repo: "app", Main: "/src/app", Path: "/src/app-lanes/eng-14-logout", Name: "eng-14-logout", Branch: "tom/eng-14-logout", Slot: 2, Managed: true}}
	fromPR.PR = &PR{Number: 21, Title: "Logout", State: "OPEN", Checks: "pass", Branch: "tom/eng-14-logout", Author: "tom", Reviewers: []string{"ana"}}
	fromPR.State = &LaneState{Review: 21, Title: "Logout", URL: "https://github.com/acme/app/pull/21", Proof: &ProofState{Status: "pass", Shots: 3, Started: ran}}
	stray := LaneView{Lane: Lane{Repo: "shop", Main: "/src/shop", Path: "/src/shop-old", Name: "shop-old", Branch: "spike"}}
	openings := []opening{{label: "a blank agent", hint: "an agent in the lane", args: []string{"open", "x", "--agent"}}}
	return viewIn{
		Lanes: []laneIn{
			{View: main, Usual: "claude"},
			{View: blocked, Openings: openings, Usual: "claude", Ticket: &ticketState{"in progress", "progress"}},
			{View: working, Openings: openings, Usual: "claude"},
			{View: shipped, Openings: openings, Usual: "claude"},
			{View: stray},
			{View: ticket, Openings: openings, Usual: "claude", Ticket: &ticketState{"In Review", "review"}, Team: "ENG"},
			{View: fromPR, Openings: openings, Usual: "claude", Team: "ENG", Sheet: &drawnSheet{Path: "/proofs/app/sheets/ENG-14/ENG-14-v2.png", Version: 2, At: ran.Add(-time.Hour)}},
		},
		PRs: []prRow{{Repo: "shop", PR: &PR{Number: 80, Title: "Bump deps", State: "OPEN", Checks: "pass", Branch: "deps/bump", Author: "ana",
			Reviewers: []string{"me"}, Review: "REVIEW_REQUIRED"}},
			// Two sub-issues of one ticket, the newer built on the older.
			familyPR(31, "eng-22-b", "eng-21-a", 22), familyPR(30, "eng-21-a", "main", 21)},
		Bases:    map[string]string{"shop": "main", "app": "main"},
		Repos:    []string{"shop", "app", "docs"},
		Trackers: map[string]string{"shop": "github", "app": "linear"},
		Me:       "me",
		Yours: []yoursIn{{Repo: "app", Ticket: kinTicket{ID: "ENG-40", Title: "Dark mode", URL: "https://linear.app/acme/issue/ENG-40", State: ticketState{"Todo", "todo"}},
			Openings: openings, Usual: "claude"},
			{Repo: "app", Ticket: kinTicket{ID: "ENG-41", Title: "Bigger buttons", URL: "https://linear.app/acme/issue/ENG-41", State: ticketState{"In Progress", "progress"}}, Openings: openings, Usual: "claude",
				Kin: &ticketKin{Self: kinTicket{ID: "ENG-41", State: ticketState{"In Progress", "progress"}}, PRs: []linkedPR{
					{Number: 21, Repo: "app", Title: "Buttons on the start page", URL: "https://github.com/acme/app/pull/21", State: "merged"},
					{Number: 22, Repo: "app", Title: "Buttons everywhere else", URL: "https://github.com/acme/app/pull/22", State: "merged"}}}}},
		Mine: []minePR{
			{PR: &PR{Number: 81, Title: "Faster images", State: "OPEN", Checks: "pass", Conflicts: true, Branch: "fast-images", Author: "me", Repo: "acme/shop"}, Why: "author", Repo: "shop"},
			{PR: &PR{Number: 5, Title: "Typo in the README", State: "OPEN", Branch: "typo", Author: "me", Repo: "someone/tool"}, Why: "author"},
			{PR: &PR{Number: 9, Title: "A new theme", State: "OPEN", Checks: "running", Branch: "theme", Author: "bo", Repo: "acme/site", Reviewers: []string{"me"}}, Why: "review"},
		},
		Phone:    &HeaderPhone{State: "connected", Lane: "415-search", Text: "connected", Tone: toneGood},
		Kinds:    []string{"claude", "codex"},
		Ready:    true,
		Interval: 3,
		Status:   StatusLine{Text: "", Tone: toneFg},
		Sources:  []Source{{Name: "github", OK: true}},
	}
}

// familyPR is a pull request for a sub-issue of ENG-20, which ENG-9 blocks when it is ENG-22.
func familyPR(number int, branch, base string, issue int) prRow {
	t := func(n int, name, kind string) kinTicket {
		id := fmt.Sprintf("ENG-%d", n)
		return kinTicket{ID: id, Title: "Ticket " + id, URL: "https://linear.app/acme/issue/" + id, State: ticketState{name, kind}}
	}
	parent, self := t(20, "In Progress", "progress"), t(issue, "In Progress", "progress")
	kin := &ticketKin{Self: self, Parent: &parent, Siblings: []kinTicket{t(21, "In Progress", "progress"), t(22, "In Progress", "progress"), t(23, "Done", "done")}}
	if issue == 22 {
		kin.BlockedBy = []kinTicket{t(8, "Done", "done"), t(9, "Todo", "todo")}
	}
	return prRow{Repo: "app", PR: &PR{Number: number, Title: self.Title, State: "OPEN", Checks: "pass", Branch: branch, Base: base, Author: "me"},
		Linked: &linkedTicket{ID: self.ID, On: "linear", Title: self.Title, URL: self.URL, State: self.State}, Kin: kin}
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

	// The ticket in front, by its tracker; the summary without the number.
	if c := blocked.Cells["ticket"]; c.Text != "#412" || c.State != "github" {
		t.Errorf("a GitHub lane's ticket is its issue: %+v", c)
	}
	links := map[string]Action{}
	for _, a := range blocked.Actions {
		links[a.ID] = a
	}
	if a := links["issue"]; a.Key != "l" || strings.Join(a.Args, " ") != "open --ticket shop/412-checkout" {
		t.Errorf("the ticket is a link: %+v", a)
	}
	if a := rows["lane:app/eng-12"]; len(a.Actions) == 0 {
		t.Error("no actions on the Linear lane")
	}
	if c := blocked.Cells["title"]; c.Text != "Checkout in one step" {
		t.Errorf("the summary is the issue's title alone: %+v", c)
	}
	eng := rows["lane:app/eng-12"]
	if c := eng.Cells["ticket"]; c.Text != "ENG-12" || c.State != "linear" || eng.Cells["icon"].State != "linear" {
		t.Errorf("a Linear lane's ticket is its identifier: %+v %+v", c, eng.Cells["icon"])
	}
	if c := eng.Cells["state"]; c.Text != "in review" || c.State != "review" {
		t.Errorf("a Linear ticket's status is its workflow state: %+v", c)
	}
	if c := rows["lane:shop/main"].Cells["ticket"]; c.Text != "main" || c.State != "lane" {
		t.Errorf("no ticket: the lane's name: %+v", c)
	}
	if c := eng.Cells["status"]; c.State != "ready" || c.Text != "no pull request yet" {
		t.Errorf("commits without a PR: %+v", c)
	}
	if c := rows["lane:shop/409-cart"].Cells["status"]; c.State != "merged" || c.Text != "merged" {
		t.Errorf("a merged lane is done: %+v", c)
	}
	if c := blocked.Cells["status"]; c.State != "me" || c.Text != "answer the agent" {
		t.Errorf("a blocked agent comes before failing checks: %+v", c)
	}

	// Every registered repo is a section, with its tracker; one without lanes says so.
	secs := map[string]Section{}
	for _, s := range v.Sections {
		secs[s.ID] = s
	}
	if s := secs["repo:app"]; s.Tracker != "linear" || s.Columns != nil {
		t.Errorf("a Linear repo has the columns every repo has: %+v", s)
	}
	if s, ok := secs["repo:docs"]; !ok || s.Empty == "" || len(s.Rows) != 0 {
		t.Errorf("a repo without lanes is listed, empty: %+v", s)
	}
	if s := secs["prs:shop"]; s.Parent != "repo:shop" || !s.Folded || s.Kind != "repo-prs" {
		t.Errorf("a repo's open PRs fold under it: %+v", s)
	}
	if c := rows["pr:shop#80"].Cells["status"]; c.State != "me" || c.Text != "your review is asked" {
		t.Errorf("a PR that asks your review is on you: %+v", c)
	}

	// Your pull requests: a known repo's opens as a lane, another's only on GitHub.
	if s := secs["mine"]; s.ID == "" || v.Sections[len(v.Sections)-1].ID != "mine" || len(s.Rows) != 3 {
		t.Fatalf("your PRs are the last section: %+v", s)
	}
	known, foreign := rows["mine:acme/shop#81"], rows["mine:someone/tool#5"]
	if c := known.Cells["status"]; c.State != "me" || !strings.Contains(c.Text, "conflicts") {
		t.Errorf("your PR with conflicts is on you: %+v", c)
	}
	if len(known.Actions) != 3 || len(foreign.Actions) != 1 || foreign.Actions[0].Args[len(foreign.Actions[0].Args)-1] != "someone/tool" {
		t.Errorf("a PR of a repo kitt does not know only opens on GitHub: %+v / %+v", known.Actions, foreign.Actions)
	}
	if c := foreign.Cells["status"]; c.State != "ready" {
		t.Errorf("your PR with nothing wrong is ready: %+v", c)
	}
	if c := rows["mine:acme/site#9"].Cells["role"]; c.State != "review" {
		t.Errorf("a review request says so: %+v", c)
	}
	if v.Header.PRsWithoutLane != 3 || v.Header.Waiting != 3 {
		t.Errorf("header: %d PRs without a lane, %d waiting", v.Header.PRsWithoutLane, v.Header.Waiting)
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
