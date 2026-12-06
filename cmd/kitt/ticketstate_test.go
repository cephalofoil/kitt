package main

import "testing"

func TestGitHubTicketState(t *testing.T) {
	lane := LaneView{Lane: Lane{Managed: true}}
	cases := []struct {
		is   issueState
		pr   *PR
		want string
	}{
		{issueState{State: "CLOSED", Reason: "COMPLETED"}, nil, "done"},
		{issueState{State: "CLOSED", Reason: "NOT_PLANNED"}, nil, "not planned"},
		{issueState{State: "OPEN"}, &PR{State: "OPEN"}, "in review"},
		{issueState{State: "OPEN"}, &PR{State: "OPEN", Draft: true}, "in progress"},
		{issueState{State: "OPEN"}, nil, "in progress"},
	}
	for _, c := range cases {
		row := lane
		row.PR = c.pr
		if got := githubTicketState(c.is, row); got.Name != c.want {
			t.Errorf("%+v with %+v: %q, want %q", c.is, c.pr, got.Name, c.want)
		}
	}
}

func TestLinearState(t *testing.T) {
	if s := linearState("In Review", "started"); s.Kind != "review" {
		t.Errorf("a started state named review is review: %+v", s)
	}
	if s := linearState("Doing", "started"); s.Kind != "progress" {
		t.Errorf("%+v", s)
	}
	if s := linearState("Shipped", "completed"); s.Kind != "done" {
		t.Errorf("%+v", s)
	}
}

func TestParseIssueStates(t *testing.T) {
	got := parseIssueStates([]byte(`{"data":{"repository":{"i412":{"state":"CLOSED","stateReason":"COMPLETED"},"i9":null}}}`))
	if got[412].State != "CLOSED" || len(got) != 1 {
		t.Errorf("%+v", got)
	}
}
