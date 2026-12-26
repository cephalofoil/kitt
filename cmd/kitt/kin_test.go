package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func famWords(items []famItem) string {
	var out []string
	for _, s := range familyOrder(items) {
		if s.Index < 0 {
			out = append(out, s.Head.ID+":")
			continue
		}
		out = append(out, fmt.Sprintf("%s%d", strings.Repeat(">", s.Depth), items[s.Index].PR))
	}
	return strings.Join(out, " ")
}

func TestFamilyOrder(t *testing.T) {
	p := func(id string) *kinTicket { return &kinTicket{ID: id} }
	for name, c := range map[string]struct {
		items []famItem
		want  string
	}{
		"the board this was made for": {[]famItem{{PR: 614}, {"S-144", p("S-18"), 612, 608}, {"S-145", p("S-18"), 611, 605}, {"S-141", p("S-18"), 610, 609},
			{"S-141", p("S-18"), 609, 605}, {"S-143", p("S-18"), 608, 607}, {"S-142", p("S-18"), 607, 605}, {"S-76", nil, 606, 0}},
			"614 S-18: >607 >608 >612 >609 >610 >611 606"},
		"under the parent's own row":    {[]famItem{{"A-2", p("A-1"), 2, 0}, {"A-9", nil, 9, 0}, {"A-1", nil, 1, 0}}, "9 1 >2"},
		"one alone gets no line":        {[]famItem{{"A-2", p("A-1"), 2, 0}, {"A-3", p("A-7"), 3, 0}}, "2 3"},
		"grandchildren":                 {[]famItem{{"A-1", nil, 1, 0}, {"A-3", p("A-2"), 3, 0}, {"A-2", p("A-1"), 2, 0}}, "1 >2 >>3"},
		"a stack without tickets":       {[]famItem{{PR: 5, Under: 4}, {PR: 6}, {PR: 4}}, "6 4 5"},
		"parents in a loop stay":        {[]famItem{{"A-1", p("A-2"), 1, 0}, {"A-2", p("A-1"), 2, 0}}, "1 >2"},
		"bases in a loop stay":          {[]famItem{{PR: 1, Under: 2}, {PR: 2, Under: 1}}, "1 2"},
		"rows without a pull request":   {[]famItem{{}, {Ticket: "A-1"}, {Ticket: "A-2", Parent: p("A-1")}}, "0 0 >0"},
		"built on one listed elsewhere": {[]famItem{{"A-2", p("A-1"), 2, 9}, {"A-3", p("A-1"), 3, 0}, {PR: 9}}, "A-1: >2 >3 9"},
	} {
		if got := famWords(c.items); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestStacks(t *testing.T) {
	pr := func(n int, branch, base string) *PR {
		return &PR{Number: n, State: "OPEN", Branch: branch, Base: base, Checks: "pass"}
	}
	fork := pr(4, "b", "main")
	fork.Cross = true
	release := pr(5, "main", "production")
	in := viewIn{Bases: map[string]string{"app": "main"}}
	low, high := pr(1, "a", "main"), pr(2, "x", "a")
	onFork := pr(3, "y", "b")
	for _, p := range []*PR{low, high, onFork, fork, release} {
		in.PRs = append(in.PRs, prRow{Repo: "app", PR: p})
	}
	s := stacksOf(in)
	if s.under("app", high) != low || s.under("app", low) != nil || s.under("app", onFork) != nil {
		t.Error("only a branch of the repo itself, and not its base branch, is built on")
	}
	if len(s.above("app", release)) != 0 {
		t.Error("nothing is built on the base branch's own pull request")
	}
	if c := afterStack(prStatus(high, "me", true), low); c.Text != "ready after #1" || c.State != "wait" {
		t.Errorf("a stacked pull request is not ready to merge: %+v", c)
	}
	high.Checks = "fail"
	if c := afterStack(prStatus(high, "me", true), low); c.Text != "checks fail" {
		t.Errorf("what is wrong with it comes first: %+v", c)
	}
}

func TestFillKinReadsLinear(t *testing.T) {
	node := func(id, typ, more string) string {
		return `{"identifier":"` + id + `","title":"T ` + id + `","url":"https://linear.app/acme/issue/` + id + `","state":{"name":"S","type":"` + typ + `"}` + more + `}`
	}
	calls := linkedWorld(t, `{"data":{"issues":{"nodes":[`+node("ENG-22", "started",
		`,"parent":`+node("ENG-20", "started", `,"children":{"nodes":[`+node("ENG-22", "started", "")+`,`+node("ENG-3", "completed", "")+`]}`)+
			`,"children":{"nodes":[]},"relations":{"nodes":[{"type":"blocks","relatedIssue":`+node("ENG-30", "unstarted", "")+`},{"type":"related","relatedIssue":`+node("ENG-31", "unstarted", "")+`}]}`+
			`,"inverseRelations":{"nodes":[{"type":"blocks","issue":`+node("ENG-8", "completed", "")+`},{"type":"blocks","issue":`+node("ENG-9", "unstarted", "")+`}]}`)+`]}}}`)
	prs := []prRow{{Repo: "app", PR: &PR{Number: 1}, Linked: &linkedTicket{ID: "ENG-22", On: "linear"}}, {Repo: "hub", PR: &PR{Number: 2}, Linked: &linkedTicket{ID: "#4", On: "github"}}}
	for range 2 {
		fillKin(map[string]linkRepo{"app": {team: "ENG"}, "hub": {}}, nil, prs, nil, nil)
	}
	if len(*calls) != 1 {
		t.Errorf("%d calls: an answer is kept for a while", len(*calls))
	}
	k := prs[0].Kin
	if k == nil || k.Parent == nil || k.Parent.ID != "ENG-20" || len(k.Siblings) != 2 || k.Siblings[0].ID != "ENG-3" {
		t.Fatalf("the parent and its sub-issues, in order: %+v", k)
	}
	if len(k.Blocks) != 1 || k.Blocks[0].ID != "ENG-30" || len(k.BlockedBy) != 2 {
		t.Errorf("only blocks are blocks: %+v", k)
	}
	if open := k.openBlockers(); len(open) != 1 || open[0].ID != "ENG-9" {
		t.Errorf("a finished ticket blocks nothing: %+v", open)
	}
	if prs[1].Kin != nil {
		t.Error("a GitHub issue was asked of Linear")
	}
}

func TestFamilyInTheView(t *testing.T) {
	v := buildView(contractInput())
	var rows []Row
	for _, s := range v.Sections {
		if s.ID == "repo:app" {
			rows = s.Rows[2:5]
			if s.Meta[0].Text != "2 lanes · 2 pull requests · 2 tickets" {
				t.Errorf("what is there: %s", s.Meta[0].Text)
			}
		}
	}
	if rows[0].Kind != "ticket" || rows[1].ID != "pr:app#30" || rows[2].ID != "pr:app#31" || rows[1].Depth != 1 || rows[2].Depth != 1 {
		t.Fatalf("the parent, then its two in merge order: %+v", rows)
	}
	if c := rows[0].Cells["status"]; c.Text != "1 of 3 done" {
		t.Errorf("how far the parent is: %+v", c)
	}
	if c := rows[2].Cells["kin"]; c.Text != "blocked by ENG-9" || c.State != "blocked" {
		t.Errorf("its open blocker: %+v", c)
	}
	if c := rows[2].Cells["status"]; c.Text != "ready after #30" {
		t.Errorf("status: %+v", c)
	}
	g := rows[2].Menu.Graph
	if g == nil || len(g.Tree) != 4 || !g.Tree[2].Self || g.Tree[2].PR != "#31" || len(g.Stack) != 2 || g.BlockedBy[0].ID != "ENG-9" {
		t.Fatalf("graph: %+v", g)
	}
	acts := map[string]bool{}
	for _, a := range graphActions(rows[2].Menu) {
		acts[a.ID] = true
	}
	for _, n := range append(append([]GraphNode{}, g.Tree...), g.Stack...) {
		if !acts[n.Action] {
			t.Errorf("%s opens nothing (%q)", n.ID, n.Action)
		}
	}
}

func TestTrimTreeKeepsWhatIsOpen(t *testing.T) {
	tree := []GraphNode{{ID: "root"}}
	for i := range 14 {
		n := GraphNode{ID: fmt.Sprint(i), State: Cell{State: "done"}}
		if i%2 == 0 {
			n.State.State = "todo"
		}
		n.Self = i == 13
		tree = append(tree, n)
	}
	kept, more := trimTree(tree)
	if len(kept) != graphTree || more != 6 || kept[0].ID != "root" || !kept[len(kept)-1].Self {
		t.Errorf("kept %d, more %d: %+v", len(kept), more, kept)
	}
}

func TestFamilyInTheTerminal(t *testing.T) {
	in := contractInput()
	d := dash{loaded: true, width: 200, prs: nestPRs(in)}
	view := ansi.Strip(d.View())
	at := -1
	for _, want := range []string{"#80", "ENG-20 Ticket ENG-20", "#30", "└ ENG-21", "#31", "└ ENG-22", "blocked by ENG-9 on #30"} {
		next := strings.Index(view, want)
		if next <= at {
			t.Fatalf("%q is not there, or not in its place:\n%s", want, view)
		}
		at = next
	}
	if len(d.prs) != len(in.PRs) {
		t.Errorf("%d rows of %d", len(d.prs), len(in.PRs))
	}
}
