package main

import "testing"

func TestLaneStatus(t *testing.T) {
	lane := func(f func(*LaneView)) LaneView {
		v := LaneView{Lane: Lane{Name: "x", Managed: true}}
		f(&v)
		return v
	}
	open := func(f func(*PR)) *PR {
		pr := &PR{Number: 7, State: "OPEN"}
		f(pr)
		return pr
	}
	cases := []struct {
		name  string
		row   LaneView
		text  string
		state string
	}{
		{"an asking agent first", lane(func(v *LaneView) { v.Agent = "blocked"; v.PR = open(func(p *PR) { p.Checks = "fail" }) }), "answer the agent", "me"},
		{"a finished agent", lane(func(v *LaneView) { v.Agent = "done" }), "look at its work", "me"},
		{"merged before not installed", lane(func(v *LaneView) { v.Install = "missing"; v.PR = &PR{State: "MERGED"} }), "merged", "merged"},
		{"a working agent says it all", lane(func(v *LaneView) { v.Agent = "working"; v.PR = open(func(p *PR) { p.Conflicts = true }) }), "", ""},
		{"not installed: the proof column says it", lane(func(v *LaneView) { v.Install = "missing" }), "not started", "wait"},
		{"a review lane", lane(func(v *LaneView) { v.State = &LaneState{ReviewLane: true, Review: 514} }), "reviewing", "wait"},
		{"conflicts", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Conflicts = true; p.Checks = "fail" }) }), "conflicts · rebase it", "me"},
		{"failing checks", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Checks = "fail" }) }), "checks fail", "me"},
		{"changes requested", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Review = "CHANGES_REQUESTED" }) }), "changes requested", "me"},
		{"a draft", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Draft = true }) }), "draft", "wait"},
		{"approved", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Review = "APPROVED" }) }), "approved · merge it", "ready"},
		{"asked reviewers", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Reviewers = []string{"ana", "bo", "cy"} }) }), "waiting for ana, bo +1", "wait"},
		{"a review the repo needs", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Review = "REVIEW_REQUIRED" }) }), "find a reviewer", "me"},
		{"nothing in the way", lane(func(v *LaneView) { v.PR = open(func(p *PR) { p.Checks = "pass" }) }), "ready to merge", "ready"},
		{"commits, no PR", lane(func(v *LaneView) { v.Ahead = 2 }), "no pull request yet", "ready"},
		{"commits and changes", lane(func(v *LaneView) { v.Ahead = 2; v.Dirty = 1 }), "work in progress", "wait"},
		{"a new lane", lane(func(v *LaneView) {}), "not started", "wait"},
	}
	for _, c := range cases {
		got := laneStatus(c.row)
		if got.Text != c.text || got.State != c.state {
			t.Errorf("%s: %q (%s), want %q (%s)", c.name, got.Text, got.State, c.text, c.state)
		}
	}
}

func TestPRStatusOfSomeoneElses(t *testing.T) {
	pr := &PR{Number: 3, State: "OPEN", Checks: "fail", Reviewers: []string{"me"}}
	if c := prStatus(pr, "me", false); c.State != "wait" || c.Text != "checks fail" {
		t.Errorf("their failing checks are theirs: %+v", c)
	}
	pr.Checks = ""
	if c := prStatus(pr, "me", false); c.State != "me" {
		t.Errorf("a review asked of you is on you: %+v", c)
	}
}

func TestParseMine(t *testing.T) {
	data := []byte(`{"data":{"viewer":{"login":"me"},
	"author":{"nodes":[{"number":5,"title":"A","url":"u","isDraft":false,"headRefName":"a","reviewDecision":null,"mergeable":"CONFLICTING",
	  "repository":{"nameWithOwner":"Acme/Shop"},"author":{"login":"me"},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]},"reviewRequests":{"nodes":[]}}]},
	"assignee":{"nodes":[{"number":5,"repository":{"nameWithOwner":"Acme/Shop"}},{"number":6,"title":"B","repository":{"nameWithOwner":"x/y"},"author":{"login":"bo"},
	  "reviewRequests":{"nodes":[{"requestedReviewer":{"login":"me"}},{"requestedReviewer":{"slug":"web"}}]}}]},
	"review":{"nodes":[{}]}}}`)
	me, list, err := parseMine(data)
	if err != nil || me != "me" || len(list) != 2 {
		t.Fatalf("me %q, %d PRs, %v", me, len(list), err)
	}
	if a := list[0]; a.Why != "author" || !a.PR.Conflicts || a.PR.Checks != "fail" || a.PR.Repo != "Acme/Shop" {
		t.Errorf("first list wins, with its state: %+v %+v", a, a.PR)
	}
	if b := list[1]; b.Why != "assigned" || len(b.PR.Reviewers) != 2 {
		t.Errorf("assigned, with reviewers and teams: %+v %+v", b, b.PR)
	}
	if slugOf("git@github.com:Acme/Shop.git") != "acme/shop" || slugOf("https://github.com/acme/shop") != "acme/shop" || slugOf("https://gitlab.com/a/b") != "" {
		t.Error("slugOf reads GitHub remotes only")
	}
}

func TestSharedAppsMarkNoLane(t *testing.T) {
	row := LaneView{Up: []string{"supabase"}, Down: []string{"web"}, Shared: []string{"supabase"}}
	if marks := laneMarks(row); len(marks) != 0 {
		t.Errorf("only a shared app up: no mark, got %+v", marks)
	}
	row.Up = append(row.Up, "web")
	row.Down = nil
	if marks := laneMarks(row); len(marks) != 1 || marks[0].ID != "up" {
		t.Errorf("its own app up: %+v", marks)
	}
}

// The review lane's PR is a PR, not a ticket: it is in its own column, a link,
// and up front the lane says that there is no ticket.
func TestReviewLaneShowsItsPRAsAPR(t *testing.T) {
	row := LaneView{Lane: Lane{Repo: "shop", Name: "review", Managed: true}}
	row.State = &LaneState{ReviewLane: true, Review: 514, Title: "#514 Faster Metro"}
	row.Linked = &linkedTicket{}
	r := laneRow(laneIn{View: row}, nil, "github")
	if c := r.Cells["ticket"]; c.Text != "no ticket" || c.State != "none" {
		t.Errorf("no ticket is said up front: %+v", c)
	}
	if c := r.Cells["pr"]; c.Text != "#514" {
		t.Errorf("the PR column too: %+v", c)
	}
	if c := r.Cells["title"]; c.Text != "Faster Metro" {
		t.Errorf("title: %+v", c)
	}
	found := false
	for _, a := range r.Actions {
		found = found || a.ID == "github"
	}
	if !found {
		t.Error("the PR number is a link")
	}
}
