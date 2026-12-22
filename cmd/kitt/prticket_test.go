package main

import (
	"strings"
	"testing"
)

const prPage = "https://github.com/acme/app/pull/"

func linkedWorld(t *testing.T, replies ...string) *[]linearCall {
	t.Helper()
	t.Setenv("LINEAR_API_KEY", sentinelKey)
	linkedCache = map[string]linkedAnswer{}
	t.Cleanup(func() { linkedCache = map[string]linkedAnswer{} })
	calls, _ := linearServer(t, replies...)
	return calls
}

func linkedJSON(kind, id, state, typ string) string {
	return `{"metadata":{"linkKind":"` + kind + `"},"issue":{"identifier":"` + id + `","title":"T ` + id + `","url":"https://linear.app/acme/issue/` + id + `","state":{"name":"` + state + `","type":"` + typ + `"}}}`
}

func TestFillLinkedAsksLinearForThePullRequestsTicket(t *testing.T) {
	calls := linkedWorld(t,
		// Sorted by address: 1, 2, 3, 4.
		`{"data":{"p0":{"nodes":[`+linkedJSON("contributes", "ENG-7", "Todo", "unstarted")+`,`+linkedJSON("closes", "ENG-42", "In Review", "started")+`]},
		  "p1":{"nodes":[]},"p2":{"nodes":[]},"p3":{"nodes":[]}}}`,
		`{"data":{"issues":{"nodes":[{"identifier":"ENG-9","title":"Nine","url":"https://linear.app/acme/issue/ENG-9","state":{"name":"Done","type":"completed"}}]}}}`)
	pr := func(n, branch string) *PR { return &PR{URL: prPage + n, Branch: branch, State: "OPEN"} }
	lane := LaneView{Lane: Lane{Repo: "app", Managed: true, Branch: "fix/upload"}, PR: pr("1", "fix/upload")}
	own := LaneView{Lane: Lane{Repo: "app", Managed: true, Branch: "x", State: &LaneState{Ticket: "ENG-1"}}, PR: pr("8", "x")}
	prs := []prRow{
		{Repo: "app", PR: pr("2", "fix/none")},
		{Repo: "app", PR: pr("3", "tom/eng-9-nine")},
		{Repo: "app", PR: pr("4", "tom/eng-999-not-there")},
		{Repo: "hub", PR: pr("5", "tom/eng-9")},
	}
	fill := func() { fillLinked(map[string]string{"app": "ENG", "hub": ""}, []*LaneView{&lane, &own}, prs, nil) }
	fill()

	if l := lane.Linked; !l.known() || l.ID != "ENG-42" || l.State.Kind != "review" {
		t.Errorf("the ticket the PR closes goes first: %+v", l)
	}
	if own.Linked != nil {
		t.Errorf("a lane with a ticket of its own is not asked for: %+v", own.Linked)
	}
	if l := prs[0].Linked; l == nil || l.known() {
		t.Errorf("Linear said there is none: %+v", l)
	}
	if l := prs[1].Linked; !l.known() || l.ID != "ENG-9" || l.State.Kind != "done" {
		t.Errorf("not linked, but the branch names it: %+v", l)
	}
	if l := prs[2].Linked; l == nil || l.known() {
		t.Errorf("a branch naming a ticket that is not there has none: %+v", l)
	}
	if prs[3].Linked != nil {
		t.Errorf("a GitHub repo's PR is not asked for: %+v", prs[3].Linked)
	}
	if q := (*calls)[0].Query; strings.Contains(q, "/pull/8") || strings.Contains(q, "/pull/5") {
		t.Errorf("asked for more than it needs: %s", q)
	}
	fill()
	if len(*calls) != 2 {
		t.Errorf("%d calls: an answer is kept for a while", len(*calls))
	}
}

func TestFillLinkedWithoutAnAnswer(t *testing.T) {
	calls := linkedWorld(t, `{"errors":[{"message":"rate limited"}]}`)
	prs := []prRow{{Repo: "app", PR: &PR{URL: prPage + "1", Branch: "fix/x"}}}
	for range 2 {
		fillLinked(map[string]string{"app": "ENG"}, nil, prs, nil)
	}
	if prs[0].Linked != nil {
		t.Errorf("no answer is not \"no ticket\": %+v", prs[0].Linked)
	}
	if len(*calls) != 1 {
		t.Errorf("%d calls: Linear is left alone for a while after an error", len(*calls))
	}
}

func TestLinkedTicketsInTheView(t *testing.T) {
	linked := &linkedTicket{ID: "ENG-42", Title: "Upload", URL: "https://linear.app/acme/issue/ENG-42", State: linearState("In Progress", "started")}
	lane := LaneView{Lane: Lane{Repo: "app", Name: "upload", Branch: "tom/eng-7-upload", Managed: true, State: &LaneState{Review: 1}},
		PR: &PR{Number: 1, State: "OPEN", Branch: "tom/eng-7-upload"}, Linked: linked}
	in := viewIn{
		Repos: []string{"app", "hub"}, Trackers: map[string]string{"app": "linear", "hub": "github"},
		Lanes: []laneIn{{View: lane, Team: "ENG"}},
		PRs: []prRow{{Repo: "app", PR: &PR{Number: 2, State: "OPEN"}, Linked: linked}, {Repo: "app", PR: &PR{Number: 3, State: "OPEN"}, Linked: &linkedTicket{}},
			{Repo: "app", PR: &PR{Number: 4, State: "OPEN"}}, {Repo: "hub", PR: &PR{Number: 5, State: "OPEN"}}},
		Mine: []minePR{{PR: &PR{Number: 6, Repo: "acme/app"}, Repo: "app", Why: "author", Linked: linked}, {PR: &PR{Number: 7, Repo: "x/y"}, Why: "author"}},
	}
	fillTicketStates(in.Lanes, nil, map[string]bool{"app": true}, in.Trackers)
	rows, cols := map[string]Row{}, map[string]string{}
	for _, s := range buildView(in).Sections {
		for _, r := range s.Rows {
			rows[r.ID] = r
		}
		for _, c := range s.Columns {
			cols[s.ID] += c.ID + " "
		}
	}
	for _, id := range []string{"lane:app/upload", "pr:app#2", "mine:acme/app#6"} {
		r := rows[id]
		if c := r.Cells["ticket"]; c.Text != "ENG-42" || c.State != "linear" || c.Action != "issue" {
			t.Errorf("%s: its ticket is a link: %+v", id, c)
		}
		if c := r.Cells["state"]; c.Text != "in progress" || c.State != "progress" {
			t.Errorf("%s: its ticket's status: %+v", id, c)
		}
	}
	if c := rows["pr:app#3"].Cells["ticket"]; c.Text != "no ticket" || c.State != "none" || c.Action != "" {
		t.Errorf("no ticket is said: %+v", c)
	}
	if c := rows["pr:app#4"].Cells["ticket"]; c.Text != "" {
		t.Errorf("nothing is claimed without an answer: %+v", c)
	}
	if _, ok := rows["pr:hub#5"].Cells["ticket"]; ok || strings.Contains(cols["prs:hub"], "ticket") {
		t.Error("a GitHub repo's pull requests have no ticket column")
	}
	for _, id := range []string{"prs:app", "mine"} {
		if !strings.HasPrefix(cols[id], "icon ticket state ") {
			t.Errorf("%s: columns %s", id, cols[id])
		}
	}
	if len(prColumns) != 5 || len(mineColumns) != 5 {
		t.Error("the shared columns were changed")
	}
}
