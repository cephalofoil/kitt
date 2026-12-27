package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// A lane's ticket status, from the tracker the repo uses: Linear's workflow
// state as the team named it, or, for GitHub issues (which are only open or
// closed), open / in progress / in review / done read with the lane's PR.
// Kind is the state in kitt's words, for its colour: backlog, todo,
// progress, review, done, canceled.

type ticketState struct {
	Name string
	Kind string
}

type issueState struct {
	State  string // OPEN | CLOSED
	Reason string // COMPLETED | NOT_PLANNED | REOPENED
	Title  string
	URL    string
}

var (
	ticketMu    sync.Mutex
	ticketCache = map[string]struct {
		at  time.Time
		key string
		got map[string]ticketState
		gh  map[int]issueState
	}{}
)

// githubIssueStates reads the state of the given issues of a GitHub repo in
// one GraphQL call, kept for maxAge.
func githubIssueStates(repoPath string, numbers []int, maxAge time.Duration) map[int]issueState {
	slug := repoSlug(repoPath)
	if slug == "" || len(numbers) == 0 {
		return nil
	}
	key := fmt.Sprint(numbers)
	// Lanes and pull requests ask for different issues of a repo: each list is kept.
	slot := "gh:" + repoPath + key
	ticketMu.Lock()
	defer ticketMu.Unlock()
	if c, ok := ticketCache[slot]; ok && c.key == key && time.Since(c.at) < maxAge {
		return c.gh
	}
	owner, name, _ := strings.Cut(slug, "/")
	var q strings.Builder
	fmt.Fprintf(&q, "query { repository(owner: %q, name: %q) {", owner, name)
	for _, n := range numbers {
		fmt.Fprintf(&q, " i%d: issue(number: %d) { state stateReason title url }", n, n)
	}
	q.WriteString(" } }")
	out, err := runTimeout("", 20*time.Second, "gh", "api", "graphql", "-f", "query="+q.String())
	got := parseIssueStates([]byte(out))
	if err != nil || got == nil {
		if c, ok := ticketCache[slot]; ok {
			return c.gh
		}
		return nil
	}
	c := ticketCache[slot]
	c.at, c.key, c.gh = time.Now(), key, got
	ticketCache[slot] = c
	return got
}

func parseIssueStates(data []byte) map[int]issueState {
	var res struct {
		Data struct {
			Repository map[string]*struct {
				State  string `json:"state"`
				Reason string `json:"stateReason"`
				Title  string `json:"title"`
				URL    string `json:"url"`
			} `json:"repository"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &res) != nil || res.Data.Repository == nil {
		return nil
	}
	out := map[int]issueState{}
	for alias, is := range res.Data.Repository {
		var n int
		if _, err := fmt.Sscanf(alias, "i%d", &n); err == nil && is != nil {
			out[n] = issueState{State: is.State, Reason: is.Reason, Title: is.Title, URL: is.URL}
		}
	}
	return out
}

// githubTicketState is a GitHub issue's status with its lane: closed as done
// or not planned; open as in review (its PR waits for review), in progress
// (a lane works on it) or open.
func githubTicketState(is issueState, row LaneView) ticketState {
	switch {
	case is.State == "CLOSED" && is.Reason == "NOT_PLANNED":
		return ticketState{"not planned", "canceled"}
	case is.State == "CLOSED":
		return ticketState{"done", "done"}
	case row.PR != nil && row.PR.State == "OPEN" && !row.PR.Draft:
		return ticketState{"in review", "review"}
	case row.Managed && !row.IsMain:
		return ticketState{"in progress", "progress"}
	}
	return ticketState{"open", "todo"}
}

// linearTicketStates reads the workflow state of the given Linear tickets in
// one call, kept for maxAge.
func linearTicketStates(ids []string, maxAge time.Duration) map[string]ticketState {
	if len(ids) == 0 {
		return nil
	}
	key := strings.Join(ids, ",")
	ticketMu.Lock()
	defer ticketMu.Unlock()
	if c, ok := ticketCache["linear"]; ok && c.key == key && time.Since(c.at) < maxAge {
		return c.got
	}
	apiKey, _, err := linearKey()
	if err != nil {
		return nil
	}
	var q strings.Builder
	q.WriteString("query {")
	for i, id := range ids {
		fmt.Fprintf(&q, " t%d: issue(id: %q) { identifier state { name type } }", i, id)
	}
	q.WriteString(" }")
	var out map[string]*struct {
		Identifier string `json:"identifier"`
		State      struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"state"`
	}
	if err := newLinear(apiKey, "").do(q.String(), nil, &out); err != nil {
		if c, ok := ticketCache["linear"]; ok {
			return c.got
		}
		return nil
	}
	got := map[string]ticketState{}
	for _, n := range out {
		if n != nil {
			got[n.Identifier] = linearState(n.State.Name, n.State.Type)
		}
	}
	ticketCache["linear"] = struct {
		at  time.Time
		key string
		got map[string]ticketState
		gh  map[int]issueState
	}{time.Now(), key, got, nil}
	return got
}

// linearState is a Linear workflow state with its kind: a started state
// whose name says review is review.
func linearState(name, typ string) ticketState {
	kind := map[string]string{"backlog": "backlog", "triage": "backlog", "unstarted": "todo", "started": "progress",
		"completed": "done", "canceled": "canceled", "duplicate": "canceled"}[typ]
	if kind == "progress" && strings.Contains(strings.ToLower(name), "review") {
		kind = "review"
	}
	if kind == "" {
		kind = "todo"
	}
	return ticketState{Name: name, Kind: kind}
}

// ticketCell is the status column's cell: the tracker's word, its kind as State.
func ticketStateCell(ts *ticketState) Cell {
	if ts == nil {
		return Cell{Text: "", Tone: toneDim, State: "none"}
	}
	tone := map[string]Tone{"backlog": toneDim, "todo": toneDim, "progress": toneWarn, "review": toneAccent, "done": toneGood, "canceled": toneDim}[ts.Kind]
	return Cell{Text: strings.ToLower(ts.Name), Tone: tone, State: ts.Kind}
}

// ownState is the lane's state when the lane has a ticket of its own, else nil.
func ownState(st *LaneState) *LaneState {
	if ownTicket(st) == nil {
		return nil
	}
	return st
}

// fillTicketStates reads the ticket status of every lane of the repos that
// show the column, one call per repo (GitHub) or one for all (Linear).
func fillTicketStates(lanes []laneIn, repos []RepoRef, shown map[string]bool, trackers map[string]string) {
	path := map[string]string{}
	for _, r := range repos {
		path[r.Name] = r.Path
	}
	numbers := map[string][]int{}
	var tickets []string
	for _, l := range lanes {
		st := ownState(l.View.State)
		if st == nil || !shown[l.View.Repo] || !l.View.Managed {
			continue
		}
		switch {
		case trackers[l.View.Repo] == "linear" && st.Ticket != "":
			tickets = append(tickets, st.Ticket)
		case st.Issue > 0:
			numbers[l.View.Repo] = append(numbers[l.View.Repo], st.Issue)
		}
	}
	gh := map[string]map[int]issueState{}
	for repo, list := range numbers {
		gh[repo] = githubIssueStates(path[repo], list, 2*time.Minute)
	}
	lin := linearTicketStates(tickets, 2*time.Minute)
	for i := range lanes {
		v := lanes[i].View
		if !shown[v.Repo] || !v.Managed {
			continue
		}
		st := ownState(v.State)
		if st == nil {
			// Not made from a ticket: the state came with the one its tracker links to it.
			if v.Linked.known() {
				lanes[i].Ticket = &v.Linked.State
			}
			continue
		}
		if trackers[v.Repo] == "linear" && st.Ticket != "" {
			if ts, ok := lin[st.Ticket]; ok {
				lanes[i].Ticket = &ts
			}
		} else if is, ok := gh[v.Repo][st.Issue]; ok && st.Issue > 0 {
			ts := githubTicketState(is, v)
			lanes[i].Ticket = &ts
		}
	}
}
