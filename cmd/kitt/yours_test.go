package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestWhatIsYoursStandsWithTheLanes(t *testing.T) {
	linked := func(id string) *linkedTicket {
		if id == "" {
			return &linkedTicket{}
		}
		return &linkedTicket{ID: id, On: "linear", URL: "u/" + id}
	}
	pr := func(n int, author, ticket, parent, branch string) prRow {
		row := prRow{Repo: "app", PR: &PR{Number: n, Title: "t", State: "OPEN", Author: author, Branch: branch, Base: "main"}, Linked: linked(ticket)}
		if parent != "" {
			row.Kin = &ticketKin{Self: kinTicket{ID: ticket}, Parent: &kinTicket{ID: parent}}
		}
		return row
	}
	yoursTicket := func(id string) yoursIn {
		return yoursIn{Repo: "app", Ticket: kinTicket{ID: id, Title: "T", URL: "u/" + id, State: ticketState{"Todo", "todo"}},
			Openings: []opening{{label: "a blank Claude", args: []string{"new", id}}}}
	}
	lane := LaneView{Lane: Lane{Repo: "app", Name: "epic", Branch: "epic", Managed: true, State: &LaneState{Ticket: "ENG-1"}}}
	stray := LaneView{Lane: Lane{Repo: "app", Name: "stray", Branch: "stray"}}
	assigned := pr(13, "ana", "", "", "assigned")
	review := pr(14, "ana", "", "", "review")
	robot := pr(15, "me", "", "", "release-please--branches--main")
	in := viewIn{
		Me: "me", Repos: []string{"app"}, Trackers: map[string]string{"app": "linear"}, Bases: map[string]string{"app": "main"}, ShowAll: true,
		Lanes: []laneIn{{View: stray}, {View: lane, Team: "ENG"}},
		PRs: []prRow{
			pr(10, "me", "", "", "mine"),
			pr(11, "ana", "ENG-2", "ENG-1", "sub-of-my-epic"),
			pr(12, "ana", "ENG-5", "", "my-ticket"),
			assigned, review, robot,
			pr(16, "ana", "ENG-90", "", "theirs"),
		},
		Mine: []minePR{
			{Repo: "app", PR: pr(10, "me", "", "", "mine").PR, Why: "author"}, {Repo: "app", PR: robot.PR, Why: "author"},
			{Repo: "app", PR: assigned.PR, Why: "assigned"}, {Repo: "app", PR: review.PR, Why: "review"},
			{PR: &PR{Number: 1, Repo: "x/y", State: "OPEN", Author: "me"}, Why: "author"},
		},
		// ENG-1 has a lane, ENG-5 a pull request: only ENG-7 needs a row.
		Yours: []yoursIn{yoursTicket("ENG-1"), yoursTicket("ENG-5"), yoursTicket("ENG-7")},
	}
	v := buildView(in)
	got := map[string]string{}
	rows := map[string]Row{}
	for _, s := range v.Sections {
		var ids []string
		for _, r := range s.Rows {
			ids = append(ids, strings.Repeat(">", r.Depth)+r.ID)
			rows[r.ID] = r
		}
		got[s.ID] = strings.Join(ids, " ")
	}
	for id, want := range map[string]string{
		"repo:app": "lane:app/epic >pr:app#11 pr:app#10 pr:app#12 pr:app#13 ticket:app/ENG-7 worktree:app/stray",
		"prs:app":  "pr:app#14 pr:app#15 pr:app#16",
		"mine":     "mine:#14 mine:x/y#1",
	} {
		if got[id] != want {
			t.Errorf("%s:\n got %s\nwant %s", id, got[id], want)
		}
	}
	if c := rows["pr:app#12"].Cells["kin"]; c.Text != "by ana" {
		t.Errorf("someone else's pull request says whose: %+v", c)
	}
	if c := rows["pr:app#10"].Cells["kin"]; c.Text != "" {
		t.Errorf("your own does not: %+v", c)
	}
	if m := rows["ticket:app/ENG-7"].Menu; len(m.Actions) != 2 || strings.Join(m.Actions[0].Args, " ") != "new ENG-7" || m.Actions[1].ID != "issue" {
		t.Errorf("enter on a ticket starts a lane: %+v", m.Actions)
	}
	if v.Header.PRsWithoutLane != 2 {
		t.Errorf("%d elsewhere", v.Header.PRsWithoutLane)
	}

	// GitHub did not say who you are: nothing gets lost.
	in.Me, in.Mine, in.Yours = "", nil, nil
	n := 0
	for _, s := range buildView(in).Sections {
		for _, r := range s.Rows {
			if r.Kind == "pr" {
				n++
			}
		}
	}
	if n != len(in.PRs) {
		t.Errorf("%d pull requests of %d", n, len(in.PRs))
	}
}

func TestReadYours(t *testing.T) {
	node := func(id, typ string, priority int) string {
		return fmt.Sprintf(`{"identifier":%q,"title":"T","url":"u","priority":%d,"state":{"name":"S","type":%q}}`, id, priority, typ)
	}
	calls := linkedWorld(t, `{"data":{"viewer":{"assignedIssues":{"nodes":[`+strings.Join([]string{node("ENG-9", "backlog", 1), node("ENG-4", "started", 0),
		node("OPS-1", "unstarted", 2), node("ENG-3", "unstarted", 1), node("ENG-5", "started", 2)}, ",")+`]}}}}`)
	repos := []RepoRef{{Name: "app"}, {Name: "app-two"}, {Name: "hub"}, {Name: "ops"}}
	links := map[string]linkRepo{"app": {team: "ENG"}, "app-two": {team: "ENG"}, "hub": {}, "ops": {team: "OPS"}}
	var got []string
	for range 2 {
		got = nil
		for _, y := range readYours(repos, links) {
			got = append(got, y.Repo+":"+y.Ticket.ID)
		}
	}
	if s := strings.Join(got, " "); s != "app:ENG-5 app:ENG-4 app:ENG-3 app:ENG-9 ops:OPS-1" {
		t.Errorf("being worked on first, then by priority, a shared team once: %s", s)
	}
	if len(*calls) != 1 || !strings.Contains((*calls)[0].Query, "assignedIssues") {
		t.Errorf("%d calls", len(*calls))
	}
}

func TestTicketStatus(t *testing.T) {
	pr := func(n int, state string) linkedPR { return linkedPR{Number: n, Repo: "api", State: state} }
	child := func(kind string) kinTicket { return kinTicket{ID: "ENG-9", State: ticketState{"S", kind}} }
	kin := func(kind string, prs ...linkedPR) *ticketKin {
		return &ticketKin{Self: kinTicket{ID: "ENG-1", State: ticketState{"S", kind}}, PRs: prs}
	}
	with := func(k *ticketKin, children ...kinTicket) *ticketKin { k.Children = children; return k }
	blocked := func(k *ticketKin, by string) *ticketKin { k.BlockedBy = []kinTicket{child(by)}; return k }
	for _, c := range []struct {
		name, want string
		pr         int
		finished   bool
		k          *ticketKin
	}{
		{"Linear did not answer", "no lane yet", 0, false, nil},
		{"todo", "not started", 0, false, kin("todo")},
		{"being worked on", "no pull request yet", 0, false, kin("progress")},
		{"all merged", "merged · done?", 3, true, kin("progress", pr(1, "merged"), pr(2, "closed"), pr(3, "merged"))},
		{"merged, never moved from todo", "merged · done?", 1, true, kin("todo", pr(1, "merged"))},
		{"one is still open elsewhere", "open in api", 2, false, kin("progress", pr(1, "merged"), pr(2, "open"), pr(3, "draft"))},
		{"a draft elsewhere", "draft in api", 1, false, kin("progress", pr(1, "draft"))},
		{"given up", "PR closed, not merged", 1, false, kin("progress", pr(1, "closed"))},
		{"merged, a sub-issue open", "1 sub-issue open", 1, false, with(kin("progress", pr(1, "merged")), child("done"), child("todo"))},
		{"all sub-issues done", "sub-issues done · done?", 0, true, with(kin("progress"), child("done"), child("done"))},
		{"merged, one sub-issue canceled", "merged so far", 1, false, with(kin("progress", pr(1, "merged")), child("done"), child("canceled"))},
		{"no pull request, one canceled", "no pull request yet", 0, false, with(kin("progress"), child("done"), child("canceled"))},
		{"the ticket itself is done", "", 1, false, kin("done", pr(1, "merged"))},
		{"sub-issues only canceled", "no pull request yet", 0, false, with(kin("progress"), child("canceled"))},
		{"merged, still blocked", "merged so far", 1, false, blocked(kin("progress", pr(1, "merged")), "todo")},
		{"merged, no longer blocked", "merged · done?", 1, true, blocked(kin("progress", pr(1, "merged")), "done")},
	} {
		status, p, finished := ticketStatus(c.k)
		n := 0
		if p != nil {
			n = p.Number
		}
		if status.Text != c.want || n != c.pr || finished != c.finished {
			t.Errorf("%s: %q #%d %v", c.name, status.Text, n, finished)
		}
	}
}

// Every sub-issue of a ticket of yours stands under it, once, whatever became of it.
func TestSubIssuesStandUnderTheirTicket(t *testing.T) {
	tk := func(id, kind string) kinTicket {
		return kinTicket{ID: id, Title: "T", URL: "u/" + id, State: ticketState{"S", kind}}
	}
	parent := tk("ENG-6", "progress")
	children := []kinTicket{tk("ENG-86", "done"), tk("ENG-109", "canceled"), tk("ENG-110", "todo"), tk("ENG-111", "progress")}
	node := func(id, typ string) string {
		return `{"identifier":"` + id + `","title":"T","url":"u","state":{"name":"S","type":"` + typ + `"},"parent":{"identifier":"ENG-6","title":"T","url":"u","state":{"name":"S","type":"started"}}}`
	}
	linkedWorld(t, `{"data":{"issues":{"nodes":[`+node("ENG-86", "completed")+`,`+node("ENG-109", "canceled")+`,`+node("ENG-110", "unstarted")+`]}}}`)
	theirs := &PR{Number: 5, State: "OPEN", Author: "ana", Branch: "b", Base: "main", URL: "u5"}
	in := viewIn{Me: "me", Repos: []string{"app"}, Trackers: map[string]string{"app": "linear"},
		PRs:   []prRow{{Repo: "app", PR: theirs, Linked: &linkedTicket{ID: "ENG-111", On: "linear"}, Kin: &ticketKin{Self: children[3], Parent: &parent}}},
		Yours: []yoursIn{{Repo: "app", Ticket: tk("ENG-1", "todo")}, {Repo: "app", Ticket: parent, Kin: &ticketKin{Self: parent, Children: children}}}}
	addSubs(&in)
	v := buildView(in)
	var got []string
	rows := map[string]Row{}
	for _, r := range v.Sections[0].Rows {
		got = append(got, strings.Repeat(">", r.Depth)+r.ID)
		rows[r.ID] = r
	}
	if s := strings.Join(got, " "); s != "ticket:app/ENG-1 ticket:app/ENG-6 >pr:app#5 >ticket:app/ENG-86 >ticket:app/ENG-109 >ticket:app/ENG-110" {
		t.Errorf("order: %s", s)
	}
	if c := rows["ticket:app/ENG-6"].Cells["kin"]; c.Text != "1 of 4 sub-issues done · 1 canceled" {
		t.Errorf("a canceled one is counted and said: %+v", c)
	}
	if m := rows["ticket:app/ENG-109"].Menu; len(m.Actions) != 1 || !m.Actions[0].Default {
		t.Errorf("a canceled ticket starts no lane: %+v", m.Actions)
	}
	if m := v.Sections[0].Meta[0].Text; m != "0 lanes · 1 pull request · 3 tickets" {
		t.Errorf("only open tickets are counted: %s", m)
	}
}

func TestLinkedPRs(t *testing.T) {
	var list []prAttachment
	if err := json.Unmarshal([]byte(`[
		{"url":"https://github.com/a/b/pull/9","title":"later","metadata":{"number":9,"status":"merged","mergedAt":"2026-01-03","closedAt":"2026-01-03","createdAt":"2026-01-02"}},
		{"url":"https://github.com/a/b/pull/7","title":"first","metadata":{"number":7,"status":"draft","closedAt":null,"mergedAt":null,"createdAt":"2026-01-01"}},
		{"url":"https://github.com/a/b/pull/10","metadata":{"number":10,"status":"closed","createdAt":"2026-01-04"}},
		{"url":"https://github.com/a/b/pull/11","metadata":{"number":11,"status":"inReview","createdAt":"2026-01-05"}},
		{"url":"https://github.com/a/b/pull/8","metadata":{"number":8,"status":"merged","branch":"release-please--branches--main"}},
		{"url":"https://github.com/a/b/issues/3","metadata":{"number":3}},
		{"url":"https://example.com","metadata":{}}]`), &list); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range linkedPRs(list) {
		got = append(got, fmt.Sprintf("%d:%s", p.Number, p.State))
	}
	if s := strings.Join(got, " "); s != "7:draft 9:merged 10:closed 11:open" {
		t.Errorf("no issues, links or releases, oldest first: %s", s)
	}
}

func TestATicketOnlyLeftToClose(t *testing.T) {
	v := buildView(contractInput())
	for _, s := range v.Sections {
		if s.ID != "repo:app" {
			continue
		}
		r := s.Rows[len(s.Rows)-1]
		if r.ID != "ticket:app/ENG-41" || r.Cells["pr"].Text != "#22 +1" {
			t.Fatalf("it goes last, with its newest pull request: %s %+v", r.ID, r.Cells["pr"])
		}
		var def []string
		for _, a := range r.Menu.Actions {
			if a.Default {
				def = append(def, a.ID)
			}
		}
		if strings.Join(def, " ") != "issue" {
			t.Errorf("enter goes to the ticket, not to a new lane: %v", def)
		}
		urls := map[string]string{}
		for _, a := range graphActions(r.Menu) {
			urls[a.ID] = a.Args[len(a.Args)-1]
		}
		if len(r.Menu.Graph.PRs) != 2 {
			t.Errorf("both pull requests: %+v", r.Menu.Graph.PRs)
		}
		for _, n := range r.Menu.Graph.PRs {
			if !strings.HasSuffix(urls[n.Action], "/pull/"+strings.TrimPrefix(n.ID, "#")) {
				t.Errorf("%s opens nothing", n.ID)
			}
		}
		return
	}
	t.Fatal("no repo:app")
}
