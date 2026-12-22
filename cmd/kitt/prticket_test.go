package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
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
	fill := func() {
		fillLinked(map[string]linkRepo{"app": {team: "ENG"}, "hub": {}}, []*LaneView{&lane, &own}, prs, nil)
	}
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
	if l := prs[3].Linked; l == nil || l.known() {
		t.Errorf("a GitHub repo's PR that closes nothing has no ticket: %+v", l)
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
		fillLinked(map[string]linkRepo{"app": {team: "ENG"}}, nil, prs, nil)
	}
	if prs[0].Linked != nil {
		t.Errorf("no answer is not \"no ticket\": %+v", prs[0].Linked)
	}
	if len(*calls) != 1 {
		t.Errorf("%d calls: Linear is left alone for a while after an error", len(*calls))
	}
}

func TestLinkedTicketsInTheView(t *testing.T) {
	linked := &linkedTicket{ID: "ENG-42", On: "linear", Title: "Upload", URL: "https://linear.app/acme/issue/ENG-42", State: linearState("In Progress", "started")}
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
	if c := rows["pr:app#3"].Cells["ticket"]; c.Text != "no ticket" || c.State != "none" || c.Action != "set-ticket" {
		t.Errorf("no ticket is said: %+v", c)
	}
	if c := rows["pr:app#4"].Cells["ticket"]; c.Text != "" {
		t.Errorf("nothing is claimed without an answer: %+v", c)
	}
	for _, id := range []string{"prs:app", "prs:hub", "mine"} {
		if !strings.HasPrefix(cols[id], "icon ticket state ") {
			t.Errorf("%s: columns %s", id, cols[id])
		}
	}
	if len(prColumns) != 5 || len(mineColumns) != 5 {
		t.Error("the shared columns were changed")
	}
}

func TestGitHubPullRequestsHaveTheIssueTheyClose(t *testing.T) {
	useFakeProgram(t, "gh", fakeProgram{Replies: []fakeReply{{"", `{"data":{"repository":{"i12":{"state":"OPEN","title":"Pay","url":"https://github.com/acme/hub/issues/12"}}}}`}}})
	ticketCache = map[string]struct {
		at  time.Time
		key string
		got map[string]ticketState
		gh  map[int]issueState
	}{}
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "remote", "add", "origin", "https://github.com/acme/hub.git")
	page := "https://github.com/acme/hub/"
	pr := &PR{Number: 5, URL: page + "pull/5", State: "OPEN", Closes: []issueRef{{3, "https://github.com/acme/other/issues/3"}, {12, page + "issues/12"}}}
	prs := []prRow{{Repo: "hub", PR: pr}}
	fillLinked(map[string]linkRepo{"hub": {path: dir}}, nil, prs, nil)
	if l := prs[0].Linked; !l.known() || l.ID != "#12" || l.On != "github" || l.Title != "Pay" || l.State.Name != "in review" {
		t.Errorf("the issue of its own repo: %+v", l)
	}
}

func TestStatusAndIssueKnowTheLinkedTicket(t *testing.T) {
	lane := linkLane(t, linearToml, LaneState{})
	calls := linkedWorld(t, `{"data":{"p0":{"nodes":[`+linkedJSON("closes", "ENG-42", "In Review", "started")+`]}}}`)
	useFakeProgram(t, "gh", fakeProgram{Replies: []fakeReply{{"", `{"number":7,"url":"` + prPage + `7","state":"OPEN"}`}}})
	cfg := loadRepoConfig(lane.Main, lane.Path)
	for range 2 {
		s := laneStatusOf(lane, cfg, laneLinked(lane, cfg))
		if s.Ticket == nil || s.Ticket.ID != "ENG-42" || s.Ticket.Title != "T ENG-42" || s.Ticket.State != "in review" || s.Ticket.Kind != "review" {
			t.Fatalf("%+v", s.Ticket)
		}
		// Another process has nothing in memory: the answer is on disk.
		forgetLinked()
	}
	if len(*calls) != 1 {
		t.Errorf("%d calls: the answer is kept between processes", len(*calls))
	}
	inDir(t, lane.Path)
	if _, _, id, err := findIssue("", ""); err != nil || id != "ENG-42" {
		t.Errorf("kitt issue: %q %v", id, err)
	}
	if laneIssue(lane) != "" {
		t.Error("nothing is posted to a ticket that is only linked")
	}
}

func TestTicketGivesALaneItsTicketAndLinksThePullRequest(t *testing.T) {
	lane := linkLane(t, linearToml, LaneState{})
	issue := `{"data":{"issue":{"id":"uuid-42","identifier":"ENG-42","title":"Upload","url":"https://linear.app/acme/issue/ENG-42"}}}`
	calls := linkedWorld(t, issue, issue, `{"data":{"attachmentLinkGitHubPR":{"success":true}}}`)
	useFakeProgram(t, "gh", fakeProgram{Replies: []fakeReply{{"", `{"number":7,"url":"` + prPage + `7","state":"OPEN"}`}}})
	inDir(t, lane.Path)
	var err error
	said := captureStdout(t, func() { err = cmdTicket([]string{"eng-42"}) })
	if err != nil || !strings.Contains(said, "is for ENG-42 now, PR #7 linked") {
		t.Fatalf("%q %v", said, err)
	}
	if e := loadState().Lanes[lane.key()]; e.Ticket != "ENG-42" || e.Title != "Upload" {
		t.Errorf("%+v", e)
	}
	if v := (*calls)[2].Variables; v["issue"] != "uuid-42" || v["url"] != prPage+"7" || v["kind"] != "contributes" {
		t.Errorf("merging must not close the ticket unless asked: %+v", v)
	}
	if err := cmdTicket([]string{"not a ticket"}); err == nil || len(*calls) != 3 {
		t.Errorf("not a ticket: %v", err)
	}
}

func TestDashShowsTheTicketsStatus(t *testing.T) {
	linked := &linkedTicket{ID: "ENG-42", On: "linear", URL: "x", State: linearState("In Review", "started")}
	lane := LaneView{Lane: Lane{Repo: "app", Name: "upload", Path: "/lanes/upload", Branch: "b", Managed: true}, PR: &PR{Number: 1, Title: "Upload", State: "OPEN"}, Linked: linked}
	d := dash{loaded: true, width: 200, rows: []LaneView{lane}, tickets: map[string]ticketState{lane.key(): {"In Progress", "progress"}},
		prs: []prRow{{Repo: "app", PR: &PR{Number: 2, Title: "Other", State: "OPEN"}, Linked: linked}}}
	text := ansi.Strip(d.View())
	for _, want := range []string{"ENG-42 Upload", "in progress", "ENG-42 Other", "in review"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	d.width = 90
	if strings.Contains(ansi.Strip(d.View()), "in progress") {
		t.Error("a narrow terminal keeps the title instead")
	}
}
