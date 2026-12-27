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

// The ticket of a pull request, as the repo's tracker has it. Linear links the
// two itself (by the branch, by "Fixes ENG-12", or by hand) and keeps the link
// on the ticket; GitHub knows the issues a pull request closes. kitt asks for
// that link and never searches a pull request's text: a ticket it only mentions
// is not its ticket.

// linkedTicket is a ticket the tracker (On: linear, github) answered with.
// Without an ID it is the answer that there is none; no answer at all is a nil
// *linkedTicket.
type linkedTicket struct {
	ID    string
	On    string
	Title string
	URL   string
	State ticketState
}

// issueRef is an issue a pull request closes, as GitHub names it.
type issueRef struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// closedIssue is the first issue of its own repo the pull request closes, nil without one.
func closedIssue(pr *PR) *issueRef {
	home, _, _ := strings.Cut(pr.URL, "/pull/")
	for i, c := range pr.Closes {
		if c.Number > 0 && (home == "" || strings.HasPrefix(strings.ToLower(c.URL), strings.ToLower(home)+"/issues/")) {
			return &pr.Closes[i]
		}
	}
	return nil
}

// known says whether there is a ticket: the tracker answered, and with one.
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
	return linkedTicket{ID: n.Identifier, On: "linear", Title: n.Title, URL: n.URL, State: linearState(n.State.Name, n.State.Type)}
}

type linkedAnswer struct {
	until time.Time
	key   string
	got   any // a map by key, of what its kind reads
	ok    bool
}

var (
	linkedMu    sync.Mutex
	linkedCache = map[string]linkedAnswer{}
)

func askLinked(kind string, want []string, ask func(*linearTracker, []string, map[string]linkedTicket) error) (map[string]linkedTicket, bool) {
	return askTracker(kind, want, linkedBatch, ask)
}

// askTracker is ask's answer for the wanted keys, batch of them a query, kept
// for a while. ok is false when Linear did not answer: then got is what it last
// said for the same keys.
func askTracker[T any](kind string, want []string, batch int, ask func(*linearTracker, []string, map[string]T) error) (got map[string]T, ok bool) {
	want = slices.Compact(slices.Sorted(slices.Values(want)))
	if len(want) == 0 {
		return nil, true
	}
	linkedMu.Lock()
	defer linkedMu.Unlock()
	key := strings.Join(want, "\n")
	last := linkedCache[kind]
	if last.key == key && time.Now().Before(last.until) {
		got, _ = last.got.(map[string]T)
		return got, last.ok
	}
	got = map[string]T{}
	now := linkedAnswer{key: key, got: got, ok: true}
	apiKey, _, err := linearKey()
	for part := range slices.Chunk(want, batch) {
		if err == nil {
			err = ask(newLinear(apiKey, ""), part, got)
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
	got, _ = now.got.(map[string]T)
	return got, now.ok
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
		filter := namedFilter(part)
		if filter == nil {
			return nil
		}
		var out struct {
			Issues struct {
				Nodes []linkedNode `json:"nodes"`
			} `json:"issues"`
		}
		if err := l.do(`query($filter: IssueFilter) { issues(first: 50, filter: $filter) { nodes { `+linkedFields+` } } }`,
			map[string]any{"filter": filter}, &out); err != nil {
			return err
		}
		for _, n := range out.Issues.Nodes {
			got[n.Identifier] = n.ticket()
		}
		return nil
	})
}

// namedFilter is the IssueFilter of the tickets with the given ids, nil without any.
func namedFilter(ids []string) map[string]any {
	var filters []map[string]any
	for _, id := range ids {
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
	return map[string]any{"or": filters}
}

// linkWant is one row that wants its ticket: the pull request's address and the
// ticket its branch names, either may be "".
type linkWant struct {
	url, named string
	to         **linkedTicket
}

// linkRepo is what fillLinked needs of a repo: its Linear team, "" when its
// tickets are on GitHub, and its checkout.
type linkRepo struct{ team, path string }

// fillLinked asks each repo's tracker for the tickets of its rows. In a Linear
// repo it is the one linked to the pull request, else the one the branch names;
// in a GitHub repo the issue the pull request closes. A row the tracker did not
// answer for keeps nil.
func fillLinked(repos map[string]linkRepo, lanes []*LaneView, prs []prRow, mine []minePR) {
	var wants []linkWant
	type closing struct {
		issue *issueRef
		row   LaneView
		to    **linkedTicket
	}
	onGitHub := map[string][]closing{}
	add := func(repo string, pr *PR, branch string, row LaneView, to **linkedTicket) {
		in, ok := repos[repo]
		if !ok {
			return
		}
		team := in.team
		if team == "" {
			if pr == nil {
				return
			}
			if c := closedIssue(pr); c != nil {
				onGitHub[repo] = append(onGitHub[repo], closing{c, row, to})
			} else {
				*to = &linkedTicket{}
			}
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
			add(l.Repo, l.PR, branch, *l, &l.Linked)
		}
	}
	for i := range prs {
		add(prs[i].Repo, prs[i].PR, prs[i].PR.Branch, LaneView{PR: prs[i].PR}, &prs[i].Linked)
	}
	for i := range mine {
		add(mine[i].Repo, mine[i].PR, mine[i].PR.Branch, LaneView{PR: mine[i].PR}, &mine[i].Linked)
	}

	for repo, list := range onGitHub {
		var numbers []int
		for _, c := range list {
			numbers = append(numbers, c.issue.Number)
		}
		slices.Sort(numbers)
		states := githubIssueStates(repos[repo].path, slices.Compact(numbers), linkedMaxAge)
		for _, c := range list {
			t := linkedTicket{ID: fmt.Sprintf("#%d", c.issue.Number), On: "github", URL: c.issue.URL}
			if is, ok := states[c.issue.Number]; ok {
				t.Title, t.State = is.Title, githubTicketState(is, c.row)
			}
			*c.to = &t
		}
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

// forgetLinked drops what was kept: a refresh a person asked for reads anew.
func forgetLinked() {
	linkedMu.Lock()
	linkedCache = map[string]linkedAnswer{}
	linkedMu.Unlock()
}
