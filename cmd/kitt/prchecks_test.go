package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// runJSON is a check run as `gh pr list --json statusCheckRollup` prints it.
func runJSON(workflow, name, conclusion, started string) string {
	status := "COMPLETED"
	if conclusion == "" {
		status = "IN_PROGRESS"
	}
	return fmt.Sprintf(`{"__typename":"CheckRun","workflowName":%q,"name":%q,"status":%q,"conclusion":%q,"startedAt":%q}`, workflow, name, status, conclusion, started)
}

func statusJSON(context, state, started string) string {
	return fmt.Sprintf(`{"__typename":"StatusContext","context":%q,"state":%q,"startedAt":%q}`, context, state, started)
}

const (
	early  = "2026-12-28T01:51:27Z"
	late   = "2026-12-28T01:51:49Z"
	noTime = "0001-01-01T00:00:00Z" // gh, for a run that has not started
)

func TestOnlyTheNewestRunOfACheckCounts(t *testing.T) {
	for name, c := range map[string]struct {
		runs []string
		want string
	}{
		"none":                           {nil, ""},
		"cancelled, then green":          {[]string{runJSON("W", "title", "CANCELLED", early), runJSON("W", "title", "SUCCESS", late)}, "pass"},
		"green, then cancelled":          {[]string{runJSON("W", "title", "SUCCESS", early), runJSON("W", "title", "CANCELLED", late)}, "fail"},
		"failed, runs again":             {[]string{runJSON("W", "title", "FAILURE", early), runJSON("W", "title", "", late)}, "running"},
		"failed, waits to run again":     {[]string{runJSON("W", "title", "FAILURE", early), runJSON("W", "title", "", noTime)}, "running"},
		"the same name in two workflows": {[]string{runJSON("A", "test", "FAILURE", early), runJSON("B", "test", "SUCCESS", late)}, "fail"},
		"a status, then green":           {[]string{statusJSON("ci", "ERROR", early), statusJSON("ci", "SUCCESS", late)}, "pass"},
		"a status and a run":             {[]string{statusJSON("ci", "FAILURE", early), runJSON("", "ci", "SUCCESS", late)}, "fail"},
		"a status that is expected":      {[]string{runJSON("W", "a", "SUCCESS", early), statusJSON("ci", "EXPECTED", late)}, "running"},
		"failing beside running":         {[]string{runJSON("W", "a", "", early), runJSON("W", "b", "TIMED_OUT", late), runJSON("W", "c", "SUCCESS", late)}, "fail"},
		"skipped ones are no problem":    {[]string{runJSON("W", "a", "SKIPPED", early), runJSON("W", "b", "SUCCESS", early)}, "pass"},
	} {
		// The order of GitHub's list says nothing: the times do.
		for range 2 {
			var list []prCheck
			if err := json.Unmarshal([]byte("["+strings.Join(c.runs, ",")+"]"), &list); err != nil || checksOf(list) != c.want {
				t.Errorf("%s: %q %v, want %q", name, checksOf(list), err, c.want)
			}
			slices.Reverse(c.runs)
		}
	}
}

func TestListPRsReadsTheChecks(t *testing.T) {
	useFakeProgram(t, "gh", fakeProgram{Replies: []fakeReply{{"pr list", `[{"number":606,"state":"OPEN","statusCheckRollup":[` +
		runJSON("W", "title", "CANCELLED", early) + "," + runJSON("W", "title", "SUCCESS", late) + `]}]`}}})
	if prs, err := listPRs(t.TempDir()); err != nil || len(prs) != 1 || prs[0].Checks != "pass" {
		t.Errorf("%+v %v", prs, err)
	}
}

func TestMineCountsOnlyTheNewestRun(t *testing.T) {
	run := func(name, conclusion, started string) string {
		return fmt.Sprintf(`{"name":%q,"status":"COMPLETED","conclusion":%q,"startedAt":%q,"checkSuite":{"workflowRun":{"workflow":{"name":"W"}}}}`, name, conclusion, started)
	}
	replaced := run("title", "CANCELLED", early) + "," + run("title", "SUCCESS", late)
	for name, c := range map[string]struct{ rollup, want string }{
		"cancelled, then green":     {`{"state":"FAILURE","contexts":{"totalCount":2,"nodes":[` + replaced + `]}}`, "pass"},
		"another one fails":         {`{"state":"FAILURE","contexts":{"totalCount":3,"nodes":[` + replaced + `,` + run("test", "FAILURE", early) + `]}}`, "fail"},
		"an app's run, no workflow": {`{"state":"FAILURE","contexts":{"totalCount":1,"nodes":[{"name":"x","status":"COMPLETED","conclusion":"FAILURE","startedAt":null,"checkSuite":{"workflowRun":null}}]}}`, "fail"},
		"more than were read":       {`{"state":"FAILURE","contexts":{"totalCount":101,"nodes":[` + replaced + `]}}`, "fail"},
		"a check still to come":     {`{"state":"EXPECTED","contexts":{"totalCount":2,"nodes":[` + replaced + `]}}`, "running"},
	} {
		var r mineRollup
		if err := json.Unmarshal([]byte(c.rollup), &r); err != nil || r.checks() != c.want {
			t.Errorf("%s: %q %v, want %q", name, r.checks(), err, c.want)
		}
	}
}

// The pull request's colour is its own, whatever the agent does or the proof came to.
func TestPRHealthIsThePullRequestsOwn(t *testing.T) {
	for name, c := range map[string]struct {
		pr   PR
		want Health
	}{
		"green":                   {PR{Checks: "pass"}, Health{"checks pass", toneGood}},
		"no checks":               {PR{}, Health{"open", toneGood}},
		"failing checks":          {PR{Checks: "fail"}, Health{"checks fail", toneBad}},
		"conflicts":               {PR{Checks: "pass", Conflicts: true}, Health{"conflicts", toneBad}},
		"running":                 {PR{Checks: "running", Review: "APPROVED"}, Health{"checks running", toneWarn}},
		"changes requested":       {PR{Checks: "pass", Review: "CHANGES_REQUESTED"}, Health{"changes requested", toneWarn}},
		"approved":                {PR{Checks: "pass", Review: "APPROVED"}, Health{"approved", toneGood}},
		"a review is out":         {PR{Checks: "pass", Reviewers: []string{"ana"}}, Health{"waiting for ana", toneGood}},
		"a draft":                 {PR{Checks: "pass", Draft: true}, Health{"draft", toneDim}},
		"a draft that fails":      {PR{Checks: "fail", Draft: true}, Health{"draft · checks fail", toneBad}},
		"a draft that runs":       {PR{Checks: "running", Draft: true}, Health{"draft · checks running", toneWarn}},
		"merged, whatever it had": {PR{State: "MERGED", Checks: "fail", Conflicts: true}, Health{"merged", toneMagenta}},
		"closed":                  {PR{State: "CLOSED", Checks: "fail"}, Health{"closed", toneDim}},
	} {
		c.pr.Number = 7
		if c.pr.State == "" {
			c.pr.State = "OPEN"
		}
		for _, agent := range []string{"", "blocked", "done", "working", "idle"} {
			for _, proof := range []string{"pass", "fail"} {
				v := LaneView{Lane: Lane{Repo: "r", Name: "x", Managed: true, State: &LaneState{Proof: &ProofState{Status: proof}}}, Agent: agent, PR: &c.pr}
				if got := laneRow(laneIn{View: v}, nil, "github").Cells["pr"].Health; got == nil || *got != c.want {
					t.Errorf("%s, agent %q, proof %s: %+v, want %+v", name, agent, proof, got, c.want)
				}
			}
		}
	}
	// Only the number is known: kitt does not say how it stands.
	v := LaneView{Lane: Lane{Repo: "r", Name: "x", Managed: true, State: &LaneState{Review: 7}}}
	if c := laneRow(laneIn{View: v}, nil, "github").Cells["pr"]; c.Text != "#7" || c.Health != nil {
		t.Errorf("%+v", c)
	}
}
