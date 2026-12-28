package main

import (
	"fmt"
	"slices"
	"strings"
)

// The status column says what a row waits for, and on whom.
// State is "me" when it is on the person (they are counted as waiting
// for you and drawn in colour), "ready" when the next step is theirs but
// nothing is wrong, "merged" or "closed" when the PR is over, "wait" when it waits on
// someone or something else, and "" when the agent's state says it all.

// Whose turn a status is (Cell.On). A problem of your own pull request is on
// you in the dashboard's colours, and the lane's work to fix.
const (
	turnYou    = "you"
	turnLane   = "lane"
	turnCI     = "ci"
	turnOthers = "others"
)

func (c Cell) turn(whose string) Cell {
	c.On = whose
	return c
}

func onMe(text string, tone Tone) Cell { return Cell{Text: text, Tone: tone, State: "me"} }
func waitFor(text string) Cell         { return Cell{Text: text, Tone: toneDim, State: "wait"} }

// laneStatus is a lane's status: its agent first (an agent that asks or is
// done wants the person most), then what its pull request waits for, then
// what is left before it has one.
func laneStatus(row LaneView) Cell {
	pr := row.PR
	switch {
	case row.Agent == "blocked":
		return onMe("answer the agent", toneBad).turn(turnYou)
	case row.Agent == "done":
		return onMe("look at its work", toneGood).turn(turnYou)
	case pr != nil && pr.State == "MERGED":
		return Cell{Text: "merged", Tone: toneMagenta, State: "merged"}
	case pr != nil && pr.State == "CLOSED":
		return Cell{Text: "PR closed", Tone: toneDim, State: "closed"}
	case row.Agent == "working":
		return Cell{Text: "", Tone: toneDim}.turn(turnLane)
	case row.Install == "installing":
		return waitFor("installing").turn(turnLane)
	case row.State != nil && row.State.ReviewLane && row.State.Review > 0:
		return waitFor("reviewing").turn(turnYou)
	case row.State != nil && row.State.ReviewLane:
		return waitFor("free · v on a pull request reviews it")
	}
	if row.State != nil && row.State.Proof != nil && row.State.Proof.Status == "fail" {
		return onMe("proof failed · p", toneBad).turn(turnLane)
	}
	if pr != nil {
		return prStatus(pr, "", true)
	}
	switch {
	case row.IsMain:
		return Cell{Text: "", Tone: toneDim}
	case row.Ahead > 0 && row.Dirty > 0:
		return waitFor("work in progress").turn(turnLane)
	case row.Ahead > 0:
		return Cell{Text: "no pull request yet", Tone: toneWarn, State: "ready"}.turn(turnLane)
	case row.Dirty > 0:
		return waitFor("uncommitted changes").turn(turnLane)
	}
	return waitFor("not started").turn(turnLane)
}

// prStatus is what an open pull request waits for. mine is set when it is
// the person's own (its problems are theirs to fix); me is their GitHub login,
// to tell a review asked of them.
func prStatus(pr *PR, me string, mine bool) Cell {
	// A draft says so whatever else it waits for.
	draft := ""
	if pr.Draft {
		draft = "draft · "
	}
	problem := func(text string, tone Tone) Cell {
		text = draft + text
		if mine {
			return onMe(text, tone).turn(turnLane)
		}
		return Cell{Text: text, Tone: tone, State: "wait", On: turnOthers}
	}
	// What the pull request's author does next: the lane or you, else someone else.
	author := func(whose string) string {
		if mine {
			return whose
		}
		return turnOthers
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
		return onMe(draft+"your review is asked", toneWarn).turn(turnYou)
	case pr.Draft:
		return waitFor("draft").turn(author(turnLane))
	case pr.Checks == "running":
		return waitFor("checks running").turn(turnCI)
	case pr.Review == "APPROVED":
		return Cell{Text: "approved · merge it", Tone: toneGood, State: "ready"}.turn(author(turnYou))
	case len(pr.Reviewers) > 0:
		return waitFor("waiting for " + people(pr.Reviewers)).turn(turnOthers)
	case pr.Review == "REVIEW_REQUIRED" && mine:
		return onMe("find a reviewer", toneWarn).turn(turnYou)
	case pr.Review == "REVIEW_REQUIRED":
		return waitFor("needs a review").turn(turnOthers)
	case mine:
		return Cell{Text: "ready to merge", Tone: toneGood, State: "ready"}.turn(turnYou)
	}
	return waitFor("open").turn(turnOthers)
}

// prHealth is how a pull request itself stands: its own conflicts, checks and
// review, never what its lane's agent does (laneStatus). Good means nothing is
// wrong and nothing runs, also while a review is out.
func prHealth(pr *PR) Health {
	switch pr.State {
	case "MERGED":
		return Health{"merged", toneMagenta}
	case "CLOSED":
		return Health{"closed", toneDim}
	}
	h := Health{"open", toneGood}
	switch {
	case pr.Conflicts:
		h = Health{"conflicts", toneBad}
	case pr.Checks == "fail":
		h = Health{"checks fail", toneBad}
	case pr.Review == "CHANGES_REQUESTED":
		h = Health{"changes requested", toneWarn}
	case pr.Checks == "running":
		h = Health{"checks running", toneWarn}
	case pr.Draft:
		return Health{"draft", toneDim}
	case pr.Review == "APPROVED":
		h.Text = "approved"
	case len(pr.Reviewers) > 0:
		h.Text = "waiting for " + people(pr.Reviewers)
	case pr.Review == "REVIEW_REQUIRED":
		h.Text = "needs a review"
	case pr.Checks == "pass":
		h.Text = "checks pass"
	}
	if pr.Draft {
		h.Text = "draft · " + h.Text
	}
	return h
}

// people is "anna", "anna, ben" or "anna, ben +2".
func people(list []string) string {
	if len(list) <= 2 {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s +%d", strings.Join(list[:2], ", "), len(list)-2)
}
