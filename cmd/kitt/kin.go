package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// How tickets and pull requests hang together: a ticket's parent and sub-issues,
// what blocks it and what it blocks (Linear keeps them), and which pull request
// is built on another (its base is the other's branch). The board nests by the
// first, orders by the last, and a row's menu draws all of it.

// kinTicket is a ticket another one hangs together with.
type kinTicket struct {
	ID    string
	Title string
	URL   string
	State ticketState
}

func (t kinTicket) over() bool { return t.State.Kind == "done" || t.State.Kind == "canceled" }

// ticketKin is what a ticket hangs together with.
type ticketKin struct {
	Self   kinTicket
	Parent *kinTicket
	// Siblings are the parent's sub-issues, the ticket among them.
	Siblings  []kinTicket
	Children  []kinTicket
	BlockedBy []kinTicket
	Blocks    []kinTicket
	// PRs are all pull requests Linear links to the ticket, the merged and
	// closed ones too, in any repo, oldest first.
	PRs []linkedPR
}

// openBlockers are the tickets that still block it.
func (k *ticketKin) openBlockers() []kinTicket {
	if k == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(k.BlockedBy), kinTicket.over)
}

// kinBatch tickets a query, with the page sizes below, stay under Linear's complexity limit.
const kinBatch = 20

const kinQuery = `query($filter: IssueFilter) { issues(first: 20, filter: $filter) { nodes { ` + linkedFields + `
  parent { ` + linkedFields + ` children(first: 30) { nodes { ` + linkedFields + ` } } }
  children(first: 30) { nodes { ` + linkedFields + ` } }
  attachments(first: 25) { nodes { title url metadata } }
  relations(first: 15) { nodes { type relatedIssue { ` + linkedFields + ` } } }
  inverseRelations(first: 15) { nodes { type issue { ` + linkedFields + ` } } }
} } }`

type kinNodes struct {
	Nodes []linkedNode `json:"nodes"`
}

func (n kinNodes) tickets() []kinTicket {
	var out []kinTicket
	for _, it := range n.Nodes {
		out = append(out, it.kin())
	}
	// Linear answers newest first; as they were written down reads better.
	slices.SortStableFunc(out, func(a, b kinTicket) int { return cmp.Compare(ticketNumber(a.ID), ticketNumber(b.ID)) })
	return out
}

func (n linkedNode) kin() kinTicket {
	t := n.ticket()
	return kinTicket{ID: t.ID, Title: t.Title, URL: t.URL, State: t.State}
}

func ticketNumber(id string) int {
	_, n, _ := strings.Cut(id, "-")
	number, _ := strconv.Atoi(n)
	return number
}

// linearKin reads what the tickets hang together with.
// Each kind of question keeps its own last answer.
func linearKin(kind string, ids []string) map[string]ticketKin {
	got, _ := askTracker(kind, ids, kinBatch, func(l *linearTracker, part []string, got map[string]ticketKin) error {
		filter := namedFilter(part)
		if filter == nil {
			return nil
		}
		var out struct {
			Issues struct {
				Nodes []struct {
					linkedNode
					Parent *struct {
						linkedNode
						Children kinNodes `json:"children"`
					} `json:"parent"`
					Children    kinNodes `json:"children"`
					Attachments struct {
						Nodes []prAttachment `json:"nodes"`
					} `json:"attachments"`
					Relations struct {
						Nodes []struct {
							Type  string      `json:"type"`
							Issue *linkedNode `json:"relatedIssue"`
						} `json:"nodes"`
					} `json:"relations"`
					Inverse struct {
						Nodes []struct {
							Type  string      `json:"type"`
							Issue *linkedNode `json:"issue"`
						} `json:"nodes"`
					} `json:"inverseRelations"`
				} `json:"nodes"`
			} `json:"issues"`
		}
		if err := l.do(kinQuery, map[string]any{"filter": filter}, &out); err != nil {
			return err
		}
		for _, n := range out.Issues.Nodes {
			k := ticketKin{Self: n.kin(), Children: n.Children.tickets(), PRs: linkedPRs(n.Attachments.Nodes)}
			if n.Parent != nil {
				parent := n.Parent.kin()
				k.Parent, k.Siblings = &parent, n.Parent.Children.tickets()
			}
			for _, r := range n.Relations.Nodes {
				if r.Type == "blocks" && r.Issue != nil {
					k.Blocks = append(k.Blocks, r.Issue.kin())
				}
			}
			for _, r := range n.Inverse.Nodes {
				if r.Type == "blocks" && r.Issue != nil {
					k.BlockedBy = append(k.BlockedBy, r.Issue.kin())
				}
			}
			got[n.Identifier] = k
		}
		return nil
	})
	return got
}

// fillKin reads what the rows' tickets hang together with, in the repos whose
// tickets are on Linear. It goes after fillLinked: it needs their tickets.
func fillKin(repos map[string]linkRepo, lanes []laneIn, prs []prRow, mine []minePR, yours []yoursIn) {
	type want struct {
		id string
		to **ticketKin
	}
	var wants []want
	add := func(repo, id string, to **ticketKin) {
		if repos[repo].team != "" && id != "" {
			wants = append(wants, want{id, to})
		}
	}
	for i := range lanes {
		if l := &lanes[i]; l.View.Managed && !l.View.IsMain {
			add(l.View.Repo, linearID(shownTicket(l.View, repos[l.View.Repo].team)), &l.Kin)
		}
	}
	for i := range prs {
		add(prs[i].Repo, prs[i].Linked.id(), &prs[i].Kin)
	}
	for i := range mine {
		add(mine[i].Repo, mine[i].Linked.id(), &mine[i].Kin)
	}
	for i := range yours {
		add(yours[i].Repo, yours[i].Ticket.ID, &yours[i].Kin)
	}
	var ids []string
	for _, w := range wants {
		ids = append(ids, w.id)
	}
	kin := linearKin("kin", ids)
	for _, w := range wants {
		if k, ok := kin[w.id]; ok {
			*w.to = &k
		}
	}
}

func linearID(t *laneTicket) string {
	if t == nil || t.On != "linear" {
		return ""
	}
	return t.ID
}

func (t *linkedTicket) id() string {
	if t == nil {
		return ""
	}
	return t.ID
}

// --- which pull request is built on which ------------------------------------------

// prStacks are a view's open pull requests by repo and branch, to tell which one
// another is built on, and by ticket.
type prStacks struct {
	byBranch map[string]*PR
	onto     map[string][]*PR
	byTicket map[string][]*PR
	bases    map[string]string
}

func stacksOf(in viewIn) prStacks {
	s := prStacks{byBranch: map[string]*PR{}, onto: map[string][]*PR{}, byTicket: map[string][]*PR{}, bases: in.Bases}
	add := func(repo string, pr *PR, ticket string) {
		// A fork's branch is no base of a pull request here, whatever its name.
		if pr == nil || pr.State != "OPEN" || pr.Cross || pr.Branch == "" || s.byBranch[repo+"\x00"+pr.Branch] != nil {
			return
		}
		s.byBranch[repo+"\x00"+pr.Branch] = pr
		s.onto[repo+"\x00"+pr.Base] = append(s.onto[repo+"\x00"+pr.Base], pr)
		if ticket != "" {
			s.byTicket[repo+"\x00"+ticket] = append(s.byTicket[repo+"\x00"+ticket], pr)
		}
	}
	for _, l := range in.Lanes {
		if l.View.Managed && !l.View.IsMain {
			add(l.View.Repo, l.View.PR, linearID(shownTicket(l.View, l.Team)))
		}
	}
	for _, p := range in.PRs {
		add(p.Repo, p.PR, p.Linked.id())
	}
	for _, list := range []map[string][]*PR{s.onto, s.byTicket} {
		for _, prs := range list {
			slices.SortFunc(prs, func(a, b *PR) int { return cmp.Compare(a.Number, b.Number) })
		}
	}
	return s
}

// under is the open pull request pr is built on, nil when it goes to the base
// branch (which may itself be the branch of a release's pull request).
func (s prStacks) under(repo string, pr *PR) *PR {
	if pr == nil || pr.State != "OPEN" || pr.Base == "" || pr.Base == s.bases[repo] || pr.Base == pr.Branch {
		return nil
	}
	return s.byBranch[repo+"\x00"+pr.Base]
}

// above are the open pull requests built on pr.
func (s prStacks) above(repo string, pr *PR) []*PR {
	if pr == nil || pr.State != "OPEN" || pr.Cross || pr.Branch == "" || pr.Branch == s.bases[repo] {
		return nil
	}
	return s.onto[repo+"\x00"+pr.Branch]
}

// afterStack is a status that knows of the pull request below: one that is
// ready still waits for that, as merging it now would only fill the other's branch.
func afterStack(status Cell, under *PR) Cell {
	if under == nil || status.State != "ready" {
		return status
	}
	return waitFor(fmt.Sprintf("ready after #%d", under.Number)).turn(turnOthers)
}

// --- the order of a section's rows ------------------------------------------------

// famItem is a row as its order needs it: its ticket and that one's parent, its
// pull request and the one it is built on (0 without).
type famItem struct {
	Ticket string
	Parent *kinTicket
	PR     int
	Under  int
}

// famSlot is a place in a section: a row (Index into the items), or the parent
// ticket of the rows after it that has no row of its own (Index -1).
type famSlot struct {
	Index int
	Depth int
	Head  *kinTicket
}

// famDepth is how deep rows nest at most.
const famDepth = 2

// familyOrder puts rows whose tickets belong together under their parent's row,
// or under a line for the parent when it has none here and two or more rows
// share it. Among rows side by side a pull request comes after the one it is
// built on; else they keep their order. Every item has exactly one slot.
func familyOrder(items []famItem) []famSlot {
	rowOf := map[string]int{}
	shared := map[string]int{}
	byPR := map[int]int{}
	for i, it := range items {
		if at, ok := rowOf[it.Ticket]; it.Ticket != "" && (!ok || it.Under == 0 && items[at].Under != 0) {
			rowOf[it.Ticket] = i
		}
		if it.Parent != nil {
			shared[it.Parent.ID]++
		}
		if it.PR != 0 {
			byPR[it.PR] = i
		}
	}
	// home is what an item is listed under: a row's index, a head's ticket, or the top.
	type home struct {
		row  int
		head string
	}
	top := home{row: -1}
	homes := make([]home, len(items))
	under := map[home][]int{}
	for i, it := range items {
		homes[i] = top
		if it.Parent != nil {
			if at, ok := rowOf[it.Parent.ID]; ok && at != i {
				homes[i] = home{row: at}
			} else if !ok && shared[it.Parent.ID] > 1 {
				homes[i] = home{row: -1, head: it.Parent.ID}
			}
		}
		under[homes[i]] = append(under[homes[i]], i)
	}

	var out []famSlot
	placed := make([]bool, len(items))
	var list func(h home, depth int)
	var place func(i, depth int)
	place = func(i, depth int) {
		if placed[i] {
			return
		}
		placed[i] = true
		out = append(out, famSlot{Index: i, Depth: depth})
		list(home{row: i}, min(depth+1, famDepth))
		for _, j := range under[homes[i]] {
			if items[j].Under != 0 && items[j].Under == items[i].PR {
				place(j, depth)
			}
		}
	}
	// waits says whether a row comes with the one it is built on, listed beside it.
	waits := func(i int) bool {
		at, ok := byPR[items[i].Under]
		return items[i].Under != 0 && ok && at != i && homes[at] == homes[i]
	}
	heads := map[string]bool{}
	list = func(h home, depth int) {
		rows := slices.Clone(under[h])
		if h != top {
			// Side by side under a ticket: the oldest pull request first, then what has none.
			slices.SortStableFunc(rows, func(a, b int) int {
				return cmp.Or(cmp.Compare(btoi(items[a].PR == 0), btoi(items[b].PR == 0)), cmp.Compare(items[a].PR, items[b].PR))
			})
		}
		for _, i := range rows {
			if !waits(i) {
				place(i, depth)
			}
		}
	}
	for i := range items {
		h := homes[i]
		switch {
		case h.head != "" && !heads[h.head]:
			heads[h.head] = true
			out = append(out, famSlot{Index: -1, Head: items[i].Parent})
			list(h, 1)
		case h == top && !waits(i):
			place(i, 0)
		}
	}
	// What only leads to itself (a loop of parents or of bases) is not lost.
	for i := range items {
		place(i, 0)
	}
	return out
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// --- what a row and its menu say of it ----------------------------------------------

// kinCell is the one thing a row says beside its title: what blocks its ticket,
// else the pull request it is built on, else how far its sub-issues are, else
// the parent it has no place under.
func kinCell(k *ticketKin, under *PR, status Cell) Cell {
	if open := k.openBlockers(); len(open) > 0 {
		text := "blocked by " + open[0].ID
		if len(open) > 1 {
			text += fmt.Sprintf(" +%d", len(open)-1)
		}
		return Cell{Text: text, Tone: toneWarn, State: "blocked"}
	}
	switch {
	case under != nil && !strings.HasPrefix(status.Text, "ready after"):
		return Cell{Text: fmt.Sprintf("on #%d", under.Number), Tone: toneDim, State: "stack"}
	case k != nil && len(k.Children) > 0:
		return Cell{Text: strings.Replace(progressOf(k.Children), " done", " sub-issues done", 1), Tone: toneDim, State: "children"}
	case k != nil && k.Parent != nil:
		return Cell{Text: "part of " + k.Parent.ID, Tone: toneDim, State: "parent"}
	}
	return Cell{Text: "", Tone: toneDim, State: "none"}
}

// addKin puts on a row what its ticket and pull request hang together with,
// and answers with what its place in the section depends on.
func addKin(r *Row, s prStacks, repo, tracker, ticket string, k *ticketKin, pr *PR) famItem {
	it := famItem{Ticket: ticket}
	if k != nil {
		it.Parent = k.Parent
	}
	under := s.under(repo, pr)
	if pr != nil {
		it.PR = pr.Number
	}
	if under != nil {
		it.Under = under.Number
		r.Cells["status"] = afterStack(r.Cells["status"], under)
	}
	if c := kinCell(k, under, r.Cells["status"]); c.Text != "" {
		r.Cells["kin"] = c
	}
	if r.Menu != nil {
		r.Menu.Graph = graphOf(s, repo, tracker, k, pr)
	}
	return it
}

// nestRows puts a section's rows in the order of their tickets (familyOrder),
// with a line for a parent that has no row here.
func nestRows(section string, rows []Row, items []famItem, s prStacks, in viewIn, repo string) []Row {
	out := make([]Row, 0, len(rows))
	for _, slot := range familyOrder(items) {
		if slot.Index < 0 {
			out = append(out, parentRow(section, slot, s, in, repo))
			continue
		}
		r := rows[slot.Index]
		r.Depth = slot.Depth
		if it := items[slot.Index]; r.Depth > 0 {
			// The row is under its parent, whose own pull request it is usually
			// built on: its place says both.
			onParent := slices.ContainsFunc(s.byTicket[repo+"\x00"+it.Parent.ID], func(p *PR) bool { return p.Number == it.Under })
			if kin := r.Cells["kin"].State; kin == "parent" || kin == "stack" && onParent {
				delete(r.Cells, "kin")
			}
		}
		out = append(out, r)
	}
	return out
}

// parentRow is the line of a parent ticket whose sub-issues the next rows are:
// how far they are, and the lane it has itself when it is elsewhere on the board.
func parentRow(section string, slot famSlot, s prStacks, in viewIn, repo string) Row {
	t, tracker := *slot.Head, in.Trackers[repo]
	r := Row{ID: "ticket:" + section + "/" + t.ID, Kind: "ticket", Cells: map[string]Cell{}, Marks: []Mark{}, Actions: []Action{}}
	r.Cells["icon"] = Cell{Text: "a ticket with sub-issues here, without a lane", Tone: toneDim, State: "linear"}
	r.Cells["ticket"] = Cell{Text: t.ID, Tone: toneFg, State: "linear", Bold: true}
	r.Cells["title"] = Cell{Text: t.Title, Tone: toneFg, Bold: true}
	if !in.NoStatus[repo] {
		r.Cells["state"] = ticketStateCell(&t.State)
	}
	if t.URL != "" {
		r.Actions = append(r.Actions, Action{ID: "issue", Key: "l", Label: ticketLabel("linear"), Detail: "open " + t.ID, Enabled: true, Args: []string{"open", "--url", t.URL}})
	}
	kin := &ticketKin{Self: t}
	var facts []string
	for _, l := range in.Lanes {
		if l.View.Repo == repo && l.View.Managed && linearID(shownTicket(l.View, l.Team)) == t.ID {
			facts = append(facts, "in a lane")
			break
		}
	}
	for _, k := range kinsOf(in, repo) {
		if k.Parent != nil && k.Parent.ID == t.ID {
			kin.Children = k.Siblings
			facts = append(facts, progressOf(k.Siblings))
			break
		}
	}
	r.Cells["status"] = Cell{Text: strings.Join(facts, " · "), Tone: toneDim, State: "wait"}
	var own *PR
	if prs := s.byTicket[repo+"\x00"+t.ID]; len(prs) > 0 {
		own = prs[0]
		r.Cells["pr"] = prWord(own)
		r.Cells["number"] = r.Cells["pr"]
		r.Actions = append(r.Actions, prLinks(own, repo, tracker, "o", "PR ")...)
	}
	linkCells(r, map[string]string{"ticket": "issue", "number": prActionID(tracker), "pr": prActionID(tracker)})
	r.Menu = &Menu{Title: t.ID, Lines: []string{t.Title}, Kinds: []string{}, Actions: r.Actions, Graph: graphOf(s, repo, tracker, kin, own)}
	return r
}

func kinsOf(in viewIn, repo string) []*ticketKin {
	var out []*ticketKin
	for _, l := range in.Lanes {
		if l.View.Repo == repo && l.Kin != nil {
			out = append(out, l.Kin)
		}
	}
	for _, p := range in.PRs {
		if p.Repo == repo && p.Kin != nil {
			out = append(out, p.Kin)
		}
	}
	for _, t := range in.Yours {
		if t.Repo == repo && t.Kin != nil {
			out = append(out, t.Kin)
		}
	}
	return out
}

// progressOf counts every sub-issue: a canceled one is not done, and is said.
func progressOf(list []kinTicket) string {
	done, canceled := 0, 0
	for _, t := range list {
		switch t.State.Kind {
		case "done":
			done++
		case "canceled":
			canceled++
		}
	}
	text := fmt.Sprintf("%d of %d done", done, len(list))
	if canceled > 0 {
		text += fmt.Sprintf(" · %d canceled", canceled)
	}
	return text
}

// Graph is what a row hangs together with, for its menu to draw.
type Graph struct {
	// Tree is the parent and its sub-issues, or the ticket and its own.
	Tree []GraphNode `json:"tree"`
	// More counts the sub-issues left out of a long tree.
	More int `json:"more,omitempty"`
	// BlockedBy and Blocks are the tickets on either side of this one.
	BlockedBy []GraphNode `json:"blocked_by"`
	Blocks    []GraphNode `json:"blocks"`
	// Stack is the order pull requests merge in, this one among them.
	Stack []GraphNode `json:"stack"`
	// PRs are the ticket's pull requests, the merged ones too, when it has any
	// the row and the stack do not show.
	PRs []GraphNode `json:"prs"`
	// Self is the row's own ticket (or pull request), between the blockers and what it blocks.
	Self GraphNode `json:"self"`
	// Actions are what a click on a node runs (GraphNode.Action); they are no buttons of the menu.
	Actions []Action `json:"actions"`
}

// GraphNode is a ticket, or a pull request of the stack.
type GraphNode struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	Depth int    `json:"depth,omitempty"`
	// Self marks the row's own.
	Self bool `json:"self,omitempty"`
	// State is the ticket's status, PR its open pull requests ("#609 #610").
	State  Cell   `json:"state"`
	PR     string `json:"pr,omitempty"`
	Action string `json:"action,omitempty"`
}

const (
	graphTree = 9
	graphSide = 4
)

// graphOf is nil when there is nothing to draw.
func graphOf(s prStacks, repo, tracker string, k *ticketKin, pr *PR) *Graph {
	g := &Graph{Tree: []GraphNode{}, BlockedBy: []GraphNode{}, Blocks: []GraphNode{}, Stack: []GraphNode{}, PRs: []GraphNode{}, Actions: []Action{}}
	has := map[string]bool{}
	act := func(a Action) string {
		if !has[a.ID] {
			has[a.ID] = true
			g.Actions = append(g.Actions, a)
		}
		return a.ID
	}
	node := func(t kinTicket, depth int) GraphNode {
		n := GraphNode{ID: t.ID, Title: t.Title, Depth: depth, Self: t.ID == k.Self.ID, State: ticketStateCell(&t.State)}
		var numbers []string
		for _, p := range s.byTicket[repo+"\x00"+t.ID] {
			numbers = append(numbers, fmt.Sprintf("#%d", p.Number))
		}
		n.PR = strings.Join(numbers, " ")
		if t.URL != "" {
			n.Action = act(Action{ID: "ticket:" + t.ID, Label: ticketLabel("linear"), Detail: "open " + t.ID, Enabled: true, Args: []string{"open", "--url", t.URL}})
		}
		return n
	}
	pull := func(p *PR) GraphNode {
		n := GraphNode{ID: fmt.Sprintf("#%d", p.Number), Title: p.Title, Self: p == pr, State: prWord(p)}
		a := prLinks(p, repo, tracker, "", "")[0]
		a.ID = fmt.Sprintf("pull:%d", p.Number)
		n.Action = act(a)
		return n
	}

	if k != nil {
		g.Self = node(k.Self, 0)
		family, root := k.Children, k.Self
		if k.Parent != nil {
			family, root = k.Siblings, *k.Parent
		}
		if len(family) > 0 || k.Parent != nil {
			g.Tree = append(g.Tree, node(root, 0))
			for _, t := range family {
				g.Tree = append(g.Tree, node(t, 1))
				// A sub-issue with sub-issues of its own shows them where it stands.
				if k.Parent != nil && t.ID == k.Self.ID {
					for _, c := range k.Children {
						g.Tree = append(g.Tree, node(c, 2))
					}
				}
			}
			g.Tree, g.More = trimTree(g.Tree)
		}
		side := func(list []kinTicket) []GraphNode {
			// What is still open first.
			list = slices.Clone(list)
			slices.SortStableFunc(list, func(a, b kinTicket) int {
				return cmp.Compare(btoi(a.over()), btoi(b.over()))
			})
			out := []GraphNode{}
			for i, t := range list {
				if i == graphSide-1 && len(list) > graphSide {
					return append(out, GraphNode{ID: fmt.Sprintf("+%d more", len(list)-i), State: Cell{Tone: toneDim, State: "none"}})
				}
				out = append(out, node(t, 0))
			}
			return out
		}
		g.BlockedBy, g.Blocks = side(k.BlockedBy), side(k.Blocks)
	}

	below, above := []GraphNode{}, s.above(repo, pr)
	seen := map[*PR]bool{pr: true}
	for p := s.under(repo, pr); p != nil && !seen[p]; p = s.under(repo, p) {
		seen[p] = true
		below = append([]GraphNode{pull(p)}, below...)
	}
	if len(below) > 0 || len(above) > 0 {
		g.Stack = append(below, pull(pr))
		if len(above) == 1 {
			g.Stack = append(g.Stack, pull(above[0]))
		} else if len(above) > 1 {
			var numbers []string
			for _, p := range above {
				numbers = append(numbers, fmt.Sprintf("#%d", p.Number))
			}
			g.Stack = append(g.Stack, GraphNode{ID: strings.Join(numbers, " "), Title: "each on #" + fmt.Sprint(pr.Number), State: Cell{Tone: toneDim, State: "open"}})
		}
	}
	if k != nil {
		shown := map[string]bool{}
		for p := range seen {
			if p != nil {
				shown[p.URL] = true
			}
		}
		for _, p := range above {
			shown[p.URL] = true
		}
		if slices.ContainsFunc(k.PRs, func(p linkedPR) bool { return !shown[p.URL] }) {
			for _, p := range k.PRs {
				g.PRs = append(g.PRs, GraphNode{ID: fmt.Sprintf("#%d", p.Number), Title: p.Title, Self: pr != nil && p.URL == pr.URL, State: prWord(p.pr()),
					Action: act(Action{ID: "linked:" + p.URL, Label: "on GitHub", Detail: fmt.Sprintf("open #%d on GitHub", p.Number), Enabled: true, Args: []string{"open", "--url", p.URL}})})
			}
		}
	}
	if len(g.Tree)+len(g.BlockedBy)+len(g.Blocks)+len(g.Stack)+len(g.PRs) == 0 {
		return nil
	}
	return g
}

// trimTree keeps a long tree short: the root, the row's own ticket and what is
// still open stay longest. more is how many went.
func trimTree(tree []GraphNode) (kept []GraphNode, more int) {
	for pass := 0; pass < 2; pass++ {
		for i := len(tree) - 1; i > 0 && len(tree) > graphTree; i-- {
			over := tree[i].State.State == "done" || tree[i].State.State == "canceled"
			if !tree[i].Self && (over || pass > 0) {
				tree = slices.Delete(tree, i, i+1)
				more++
			}
		}
	}
	return tree, more
}

// nestPRs puts the terminal dashboard's pull requests in the board's order.
func nestPRs(in viewIn) []prRow {
	stack := stacksOf(in)
	var out []prRow
	var repos []string
	for _, p := range in.PRs {
		if !slices.Contains(repos, p.Repo) {
			repos = append(repos, p.Repo)
		}
	}
	for _, repo := range repos {
		var rows []prRow
		var items []famItem
		for _, p := range in.PRs {
			if p.Repo != repo {
				continue
			}
			it := famItem{Ticket: p.Linked.id(), PR: p.PR.Number}
			if p.Kin != nil {
				it.Parent = p.Kin.Parent
			}
			if p.Under = stack.under(repo, p.PR); p.Under != nil {
				it.Under = p.Under.Number
			}
			rows, items = append(rows, p), append(items, it)
		}
		var head *kinTicket
		for _, slot := range familyOrder(items) {
			if slot.Index < 0 {
				head = slot.Head
				continue
			}
			p := rows[slot.Index]
			p.Depth, p.Head, head = slot.Depth, head, nil
			out = append(out, p)
		}
	}
	return out
}
