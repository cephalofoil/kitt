package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The ticket of a pull request, as Linear has it: Linear links the two itself
// (by the branch, by "Fixes ENG-12", or by hand) and keeps the link on the
// ticket. kitt asks for that link and never searches a pull request's text: a
// ticket it only mentions is not its ticket.

// linkedTicket is a ticket Linear answered with. Without an ID it is Linear's
// answer that there is none; no answer at all is a nil *linkedTicket.
type linkedTicket struct {
	ID    string
	Title string
	URL   string
	State ticketState
}

// known says whether there is a ticket: Linear answered, and with one.
func (t *linkedTicket) known() bool { return t != nil && t.ID != "" }

const (
	linkedFields = `identifier title url state { name type }`
	// linkedBatch keeps one query well under Linear's complexity limit.
	linkedBatch = 40
	// linkedMaxAge is how long an answer is kept, linkedRetry how long kitt
	// leaves Linear alone after it did not answer: the dashboard reads every few seconds.
	linkedMaxAge = 2 * time.Minute
	linkedRetry  = 30 * time.Second
)

type linkedNode struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	State      struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
}

func (n linkedNode) ticket() linkedTicket {
	return linkedTicket{ID: n.Identifier, Title: n.Title, URL: n.URL, State: linearState(n.State.Name, n.State.Type)}
}

type linkedAnswer struct {
	until time.Time
	key   string
	got   map[string]linkedTicket
	ok    bool
}

var (
	linkedMu    sync.Mutex
	linkedCache = map[string]linkedAnswer{}
)

// askLinked is ask's answer for the wanted keys, kept for a while. ok is false
// when Linear did not answer: then got is what it last said for the same keys.
func askLinked(kind string, want []string, ask func(*linearTracker, []string, map[string]linkedTicket) error) (got map[string]linkedTicket, ok bool) {
	want = slices.Compact(slices.Sorted(slices.Values(want)))
	if len(want) == 0 {
		return nil, true
	}
	linkedMu.Lock()
	defer linkedMu.Unlock()
	key := strings.Join(want, "\n")
	last := linkedCache[kind]
	if last.key == key && time.Now().Before(last.until) {
		return last.got, last.ok
	}
	now := linkedAnswer{key: key, got: map[string]linkedTicket{}, ok: true}
	apiKey, _, err := linearKey()
	for part := range slices.Chunk(want, linkedBatch) {
		if err == nil {
			err = ask(newLinear(apiKey, ""), part, now.got)
		}
	}
	now.until = time.Now().Add(linkedMaxAge)
	if err != nil {
		now.until, now.ok, now.got = time.Now().Add(linkedRetry), false, nil
		if last.key == key {
			now.ok, now.got = last.ok, last.got
		}
	}
	linkedCache[kind] = now
	return now.got, now.ok
}

// linearTicketsOfPRs are the tickets Linear links to the pull requests, by the
// pull request's address.
func linearTicketsOfPRs(urls []string) (map[string]linkedTicket, bool) {
	return askLinked("prs", urls, func(l *linearTracker, part []string, got map[string]linkedTicket) error {
		var q strings.Builder
		q.WriteString("query {")
		for i, u := range part {
			// A JSON string is a GraphQL string.
			address, _ := json.Marshal(u)
			fmt.Fprintf(&q, " p%d: attachmentsForURL(url: %s, first: 10) { nodes { metadata issue { %s } } }", i, address, linkedFields)
		}
		q.WriteString(" }")
		var out map[string]struct {
			Nodes []linkedAttachment `json:"nodes"`
		}
		if err := l.do(q.String(), nil, &out); err != nil {
			return err
		}
		for i, u := range part {
			if t := pickLinked(out[fmt.Sprintf("p%d", i)].Nodes); t != nil {
				got[u] = *t
			}
		}
		return nil
	})
}

type linkedAttachment struct {
	Metadata struct {
		LinkKind string `json:"linkKind"`
	} `json:"metadata"`
	Issue *linkedNode `json:"issue"`
}

// pickLinked is the one ticket a row shows of a pull request linked to several:
// the one it closes, else one it contributes to, else the first.
func pickLinked(nodes []linkedAttachment) *linkedTicket {
	rank := map[string]int{"closes": 1, "contributes": 2}
	var best *linkedTicket
	at := 0
	for _, n := range nodes {
		if n.Issue == nil || n.Issue.Identifier == "" {
			continue
		}
		if r := cmp.Or(rank[n.Metadata.LinkKind], 3); best == nil || r < at {
			t := n.Issue.ticket()
			best, at = &t, r
		}
	}
	return best
}

// linearTicketsNamed are the tickets of the given ids that exist. A branch may
// name one that does not, which Linear's issue(id) refuses the whole query for:
// so they are filtered for.
func linearTicketsNamed(ids []string) (map[string]linkedTicket, bool) {
	return askLinked("named", ids, func(l *linearTracker, part []string, got map[string]linkedTicket) error {
		var filters []map[string]any
		for _, id := range part {
			team, n, _ := strings.Cut(id, "-")
			number, err := strconv.Atoi(n)
			if err != nil {
				continue
			}
			filters = append(filters, map[string]any{"team": map[string]any{"key": map[string]any{"eq": team}}, "number": map[string]any{"eq": number}})
		}
		if len(filters) == 0 {
			return nil
		}
		var out struct {
			Issues struct {
				Nodes []linkedNode `json:"nodes"`
			} `json:"issues"`
		}
		if err := l.do(`query($filter: IssueFilter) { issues(first: 50, filter: $filter) { nodes { `+linkedFields+` } } }`,
			map[string]any{"filter": map[string]any{"or": filters}}, &out); err != nil {
			return err
		}
		for _, n := range out.Issues.Nodes {
			got[n.Identifier] = n.ticket()
		}
		return nil
	})
}

// linkWant is one row that wants its ticket: the pull request's address and the
// ticket its branch names, either may be "".
type linkWant struct {
	url, named string
	to         **linkedTicket
}

// fillLinked asks Linear for the tickets of the rows of Linear repos: the one
// linked to the pull request, else the one the branch names. teams are the
// repos' Linear teams, "" for a repo on GitHub. A row Linear did not answer
// for keeps nil.
func fillLinked(teams map[string]string, lanes []*LaneView, prs []prRow, mine []minePR) {
	var wants []linkWant
	add := func(repo string, pr *PR, branch string, to **linkedTicket) {
		team := teams[repo]
		if team == "" {
			return
		}
		w := linkWant{named: ticketInBranch(branch, team), to: to}
		if pr != nil {
			w.url = pr.URL
		}
		if w.url != "" || w.named != "" {
			wants = append(wants, w)
		}
	}
	for _, l := range lanes {
		// A lane made from a ticket or an issue knows its own.
		if l.Managed && ownTicket(l.State) == nil {
			branch := l.Branch
			if l.State != nil {
				branch = cmp.Or(branch, l.State.Branch)
			}
			add(l.Repo, l.PR, branch, &l.Linked)
		}
	}
	for i := range prs {
		add(prs[i].Repo, prs[i].PR, prs[i].PR.Branch, &prs[i].Linked)
	}
	for i := range mine {
		add(mine[i].Repo, mine[i].PR, mine[i].PR.Branch, &mine[i].Linked)
	}

	var urls, names []string
	for _, w := range wants {
		if w.url != "" {
			urls = append(urls, w.url)
		}
	}
	linked, linkedOK := linearTicketsOfPRs(urls)
	for _, w := range wants {
		if _, ok := linked[w.url]; !ok && w.named != "" {
			names = append(names, w.named)
		}
	}
	named, namedOK := linearTicketsNamed(names)
	for _, w := range wants {
		if t, ok := linked[w.url]; ok {
			*w.to = &t
		} else if t, ok := named[w.named]; ok {
			*w.to = &t
		} else if linkedOK && (w.named == "" || namedOK) {
			*w.to = &linkedTicket{}
		}
	}
}

// linearTeams are the repos' Linear teams, for fillLinked.
func linearTeams(repos []RepoRef) map[string]string {
	teams := map[string]string{}
	for _, r := range repos {
		teams[r.Name] = loadRepoConfig(r.Path, "").Tracker.linearTeam()
	}
	return teams
}
