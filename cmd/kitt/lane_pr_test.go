package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// prJSON is a pull request as `gh pr list --json` prints it.
func prJSON(number int, branch, state, head, closed string) string {
	at := "null"
	if closed != "" {
		at = fmt.Sprintf("%q", closed)
	}
	return fmt.Sprintf(`{"number":%d,"headRefName":%q,"state":%q,"headRefOid":%q,"closedAt":%s}`, number, branch, state, head, at)
}

// laneWithPRs is a lane whose branch is in none of the lists kitt reads: gh
// answers with it only when asked for the branch.
func laneWithPRs(t *testing.T, byBranch string) (Lane, func() int) {
	t.Helper()
	w := newLaneWorld(t)
	if err := w.new("old"); err != nil {
		t.Fatal(err)
	}
	lane, err := findLane("old")
	if err != nil {
		t.Fatal(err)
	}
	forgetPRs()
	t.Cleanup(forgetPRs)
	calls := useFakeProgram(t, "gh", fakeProgram{Replies: []fakeReply{
		{"--head " + lane.Branch, strings.ReplaceAll(byBranch, "HEAD", lane.Head)},
		{"--state open", "[]"},
		{"--state all", "[" + prJSON(99, "someone-elses", "MERGED", "fff", "2026-12-01T00:00:00Z") + "]"},
	}})
	return lane, func() int { return strings.Count(calls(), "--head "+lane.Branch) }
}

func TestLanePRBeyondTheNewest(t *testing.T) {
	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	const before = "2020-01-01T00:00:00Z"
	for name, c := range map[string]struct {
		answer string
		number int
		state  string
	}{
		"merged":                           {"[" + prJSON(5, "b", "MERGED", "abc", later) + "]", 5, "MERGED"},
		"closed":                           {"[" + prJSON(5, "b", "CLOSED", "abc", later) + "]", 5, "CLOSED"},
		"open before newest":               {"[" + prJSON(6, "b", "CLOSED", "abc", later) + "," + prJSON(5, "b", "OPEN", "abc", "") + "]", 5, "OPEN"},
		"an older branch of the same name": {"[" + prJSON(5, "b", "MERGED", "abc", before) + "]", 0, ""},
		"adopted after the merge":          {"[" + prJSON(5, "b", "MERGED", "HEAD", before) + "]", 5, "MERGED"},
		"none":                             {"[]", 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			lane, asked := laneWithPRs(t, c.answer)
			for range 3 {
				pr := lanePRs(lane.Main, []Lane{lane}, time.Minute)[lane.Branch]
				if c.number == 0 && pr != nil || c.number != 0 && (pr == nil || pr.Number != c.number || pr.State != c.state) {
					t.Fatalf("%+v", pr)
				}
			}
			if n := asked(); n != 1 {
				t.Errorf("GitHub was asked %d times for the branch, the answer is kept", n)
			}
		})
	}
}

func TestRmMergedFindsAnOldPullRequest(t *testing.T) {
	later := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	lane, _ := laneWithPRs(t, "["+prJSON(5, "b", "MERGED", "HEAD", later)+"]")
	if err := cmdRmMerged("r", false); err != nil {
		t.Fatal(err)
	}
	if exists(lane.Path) {
		t.Error("the lane's pull request is merged: it goes")
	}
}
