package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func overviewText(in viewIn, repo string) string {
	var b strings.Builder
	printOverview(&b, buildView(in), repo)
	return b.String()
}

// groupOf is the title of the group the line with this text stands in, "" without one.
func groupOf(out, text string) string {
	group := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") {
			group, _, _ = strings.Cut(strings.TrimSpace(line), " (")
		} else if strings.Contains(line, text) {
			return group
		}
	}
	return ""
}

func TestOverviewSaysWhoseTurnItIs(t *testing.T) {
	out := overviewText(contractInput(), "")
	for text, want := range map[string]string{
		"lane 412-checkout":  "your turn",                // its agent asks
		"lane 415-search":    "a lane's turn",            // its agent works
		"lane 409-cart":      "merged or closed",         // merged, its ticket's state unknown
		"lane eng-12":        "a lane's turn",            // commits without a pull request
		"lane eng-14-logout": "waits for something else", // a reviewer
		"ENG-40":             "not started",
		"ENG-41":             "does not fit together", // merged, the ticket in progress
		"acme/site#9":        "your turn",             // your review is asked
	} {
		if got := groupOf(out, text); got != want {
			t.Errorf("%s stands under %q, want %q\n%s", text, got, want, out)
		}
	}
	if strings.Contains(out, "shop-old") {
		t.Error("a worktree that is no lane is not work")
	}
}

func TestOverviewStates(t *testing.T) {
	lane := func(name string, pr *PR, state ticketState, kin *ticketKin) laneIn {
		view := LaneView{Lane: Lane{Repo: "app", Main: "/a", Path: "/l/" + name, Name: name, Branch: name, Slot: 1, Managed: true}, PR: pr,
			Agent: "idle", Ahead: 1}
		view.State = &LaneState{Ticket: strings.ToUpper(name), Title: "T"}
		return laneIn{View: view, Team: "ENG", Ticket: &state, Kin: kin}
	}
	progress, done := ticketState{"In Progress", "progress"}, ticketState{"Done", "done"}
	blocked := &ticketKin{Self: kinTicket{ID: "ENG-7", State: progress}, BlockedBy: []kinTicket{{ID: "ENG-1", State: progress}}}
	in := viewIn{Repos: []string{"app"}, Trackers: map[string]string{"app": "linear"}, Me: "me", Lanes: []laneIn{
		lane("eng-1", &PR{Number: 11, State: "OPEN", Checks: "running"}, progress, nil),
		lane("eng-2", &PR{Number: 12, State: "OPEN", Checks: "fail"}, progress, nil),
		lane("eng-3", &PR{Number: 13, State: "OPEN", Checks: "pass"}, progress, nil),
		lane("eng-4", &PR{Number: 14, State: "MERGED"}, progress, nil),
		lane("eng-5", &PR{Number: 15, State: "MERGED"}, done, nil),
		lane("eng-6", &PR{Number: 16, State: "OPEN", Checks: "pass"}, done, nil),
		lane("eng-7", &PR{Number: 17, State: "OPEN", Checks: "pass"}, progress, blocked),
	}}
	out := overviewText(in, "app")
	for text, want := range map[string]string{
		"#11": "CI's turn", "#12": "a lane's turn", "#13": "your turn", "#14": "does not fit together",
		"#15": "merged or closed", "#16": "does not fit together", "#17": "does not fit together",
	} {
		if got := groupOf(out, text); got != want {
			t.Errorf("%s stands under %q, want %q", text, got, want)
		}
	}
	for _, want := range []string{"merged, ticket still in progress", "ticket done, pull request still open", "but its ticket is blocked", "blocked by ENG-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is not said:\n%s", want, out)
		}
	}
}

// Every lane, pull request and open ticket of the dashboard's list is there, once.
func TestOverviewHoldsWhatTheDashboardShows(t *testing.T) {
	v := buildView(contractInput())
	var b strings.Builder
	printOverview(&b, v, "")
	want := 0
	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			parent := strings.HasPrefix(r.ID, "ticket:"+sec.ID+"/")
			if sec.Kind != "repo-prs" && r.Kind != "main" && r.Kind != "worktree" && !parent {
				want++
			}
		}
	}
	if got := strings.Count(b.String(), "\n    "); got != want {
		t.Errorf("%d lines for %d rows:\n%s", got, want, b.String())
	}
}

func TestOverviewStaysShort(t *testing.T) {
	in := viewIn{Repos: []string{"app"}, Trackers: map[string]string{"app": "linear"}}
	for i := range 10 {
		name := fmt.Sprintf("eng-%d", i)
		view := LaneView{Lane: Lane{Repo: "app", Name: name, Path: "/" + name, Branch: name, Managed: true}, Ahead: i % 3,
			PR: &PR{Number: 100 + i, State: "OPEN", Checks: []string{"pass", "fail", "running"}[i%3]}}
		view.State = &LaneState{Ticket: strings.ToUpper(name), Title: strings.Repeat("long ", 40)}
		in.Lanes = append(in.Lanes, laneIn{Team: "ENG", View: view})
	}
	for i := range 30 {
		in.Yours = append(in.Yours, yoursIn{Repo: "app", Ticket: kinTicket{ID: fmt.Sprintf("ENG-%d", 200+i), State: ticketState{"Todo", "todo"}}})
	}
	out := overviewText(in, "app")
	if n := strings.Count(out, "\n"); n > 30 {
		t.Errorf("%d lines for ten lanes:\n%s", n, out)
	}
	if !strings.Contains(out, "+ 22 more") {
		t.Errorf("the tickets left out are not counted:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if len([]rune(line)) > 160 {
			t.Errorf("a line of %d: %s", len([]rune(line)), line)
		}
	}
}

// The dashboard's own file is used while kitt serve keeps it current, and not after.
func TestOverviewReadsTheDashboardsView(t *testing.T) {
	newLaneWorld(t)
	now := time.Now()
	write := func(at time.Time) {
		v := buildView(contractInput())
		v.GeneratedAt = at.UTC().Format(time.RFC3339)
		if err := writeJSON(uiFile("view.json"), v); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(uiDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uiFile("serve.pid"), []byte(fmt.Sprint(os.Getppid())), 0o644); err != nil {
		t.Fatal(err)
	}
	useFakeProgram(t, "gh", fakeProgram{Exit: 1})
	write(now)
	if v := overviewView(false, now); v.Header.Lanes != 6 {
		t.Errorf("the dashboard's view is not used: %d lanes", v.Header.Lanes)
	}
	if v := overviewView(true, now); v.Header.Lanes == 6 {
		t.Error("--fresh reads anew")
	}
	older := buildView(contractInput())
	older.GeneratedAt = now.UTC().Format(time.RFC3339)
	for _, sec := range older.Sections {
		for _, r := range sec.Rows {
			c := r.Cells["status"]
			c.On = ""
			r.Cells["status"] = c
		}
	}
	if err := writeJSON(uiFile("view.json"), older); err != nil {
		t.Fatal(err)
	}
	if v := overviewView(false, now); v.Header.Lanes == 6 {
		t.Error("the view of an older kitt serve, without whose turn it is, is not used")
	}
	write(now.Add(-5 * time.Minute))
	if v := overviewView(false, now); v.Header.Lanes == 6 {
		t.Error("a view nobody keeps current is not used")
	}
}
