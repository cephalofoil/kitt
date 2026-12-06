package main

import (
	"fmt"
	"slices"
	"strings"
)

// The status column says what a row waits for, and on whom, as guss's WAITING
// does. State is "me" when it is on the person (they are counted as waiting
// for you and drawn in colour), "ready" when the next step is theirs but
// nothing is wrong, "merged" or "closed" when the PR is over, "wait" when it waits on
// someone or something else, and "" when the agent's state says it all.

func onMe(text string, tone Tone) Cell { return Cell{Text: text, Tone: tone, State: "me"} }
func waitFor(text string) Cell         { return Cell{Text: text, Tone: toneDim, State: "wait"} }

// laneStatus is a lane's status: its agent first (an agent that asks or is
// done wants the person most), then what its pull request waits for, then
// what is left before it has one.
func laneStatus(row LaneView) Cell {
	pr := row.PR
	switch {
	case row.Agent == "blocked":
		return onMe("answer the agent", toneBad)
	case row.Agent == "done":
		return onMe("look at its work", toneGood)
	case pr != nil && pr.State == "MERGED":
		return Cell{Text: "merged", Tone: toneMagenta, State: "merged"}
	case pr != nil && pr.State == "CLOSED":
		return Cell{Text: "PR closed", Tone: toneDim, State: "closed"}
	case row.Agent == "working":
		return Cell{Text: "", Tone: toneDim}
	case row.Install == "installing":
		return waitFor("installing")
	case row.State != nil && row.State.ReviewLane && row.State.Review > 0:
		return waitFor(fmt.Sprintf("reviewing #%d", row.State.Review))
	case row.State != nil && row.State.ReviewLane:
		return waitFor("free · v on a pull request reviews it")
	}
	if row.State != nil && row.State.Proof != nil && row.State.Proof.Status == "fail" {
		return onMe("proof failed · p", toneBad)
	}
	if pr != nil {
		return prStatus(pr, "", true)
	}
	switch {
	case row.IsMain:
		return Cell{Text: "", Tone: toneDim}
	case row.Ahead > 0 && row.Dirty > 0:
		return waitFor("work in progress")
	case row.Ahead > 0:
		return Cell{Text: "no pull request yet", Tone: toneWarn, State: "ready"}
	case row.Dirty > 0:
		return waitFor("uncommitted changes")
	}
	return waitFor("not started")
}

// prStatus is what an open pull request waits for. mine is set when it is
// the person's own (its problems are theirs to fix); me is their GitHub login,
// to tell a review asked of them.
func prStatus(pr *PR, me string, mine bool) Cell {
	problem := func(text string, tone Tone) Cell {
		if mine {
			return onMe(text, tone)
		}
		return Cell{Text: text, Tone: tone, State: "wait"}
	}
	asked := me != "" && slices.Contains(pr.Reviewers, me)
	switch {
	case pr.State == "MERGED":
		return Cell{Text: "merged", Tone: toneMagenta, State: "merged"}
	case pr.State == "CLOSED":
		return Cell{Text: "PR closed", Tone: toneDim, State: "closed"}
	case pr.Conflicts:
		return problem("conflicts · rebase it", toneBad)
	case pr.Checks == "fail":
		return problem("checks fail", toneBad)
	case pr.Review == "CHANGES_REQUESTED":
		return problem("changes requested", toneWarn)
	case asked && !mine:
		return onMe("your review is asked", toneWarn)
	case pr.Draft:
		return waitFor("draft")
	case pr.Checks == "running":
		return waitFor("checks running")
	case pr.Review == "APPROVED":
		return Cell{Text: "approved · merge it", Tone: toneGood, State: "ready"}
	case len(pr.Reviewers) > 0:
		return waitFor("waiting for " + people(pr.Reviewers))
	case pr.Review == "REVIEW_REQUIRED" && mine:
		return onMe("find a reviewer", toneWarn)
	case pr.Review == "REVIEW_REQUIRED":
		return waitFor("needs a review")
	case mine:
		return Cell{Text: "ready to merge", Tone: toneGood, State: "ready"}
	}
	return waitFor("open")
}

// people is "anna", "anna, ben" or "anna, ben +2".
func people(list []string) string {
	if len(list) <= 2 {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(list[:2], ", "), len(list)-2)
}
