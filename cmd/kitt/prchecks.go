package main

import (
	"cmp"
	"time"
)

// prCheck is one entry of a pull request's statusCheckRollup, as gh prints it: a
// check run (Name, Workflow, Status, Conclusion), or a commit status (Context, State).
type prCheck struct {
	Name       string    `json:"name"`
	Workflow   string    `json:"workflowName"`
	Context    string    `json:"context"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	State      string    `json:"state"`
	Started    time.Time `json:"startedAt"`
}

func (c prCheck) result() string {
	switch cmp.Or(c.Conclusion, c.State) {
	case "FAILURE", "ERROR", "TIMED_OUT", "CANCELLED", "ACTION_REQUIRED", "STARTUP_FAILURE":
		return "fail"
	case "PENDING", "EXPECTED":
		return "running"
	}
	if c.Status != "" && c.Status != "COMPLETED" {
		return "running"
	}
	return "pass"
}

// after says whether c is a later run than old, which stands before it in the
// list. A run that waits for its start has no time yet: it is the newest.
func (c prCheck) after(old prCheck) bool {
	if c.Started.IsZero() || old.Started.IsZero() {
		return c.Started.IsZero()
	}
	return !c.Started.Before(old.Started)
}

// checksOf is what a pull request's checks come to: fail, running, pass, or ""
// without any. GitHub lists every run of a check on the commit; only the newest
// counts, as in `gh pr checks`: a cancelled run a later one replaced is over.
func checksOf(list []prCheck) string {
	type key struct{ workflow, name, context string }
	newest := map[key]prCheck{}
	for _, c := range list {
		k := key{c.Workflow, c.Name, c.Context}
		if old, ok := newest[k]; !ok || c.after(old) {
			newest[k] = c
		}
	}
	all := ""
	for _, c := range newest {
		switch r := c.result(); {
		case r == "fail":
			return "fail"
		case r == "running" || all == "":
			all = r
		}
	}
	return all
}
