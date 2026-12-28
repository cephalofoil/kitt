package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// The view model: everything a UI shows of kitt, decided here and only here
// (docs/principles.md 1 and 2). `kitt serve` writes it to view.json, `kitt view`
// prints it once, and the herdr app's mod draws it without deciding anything.
// Its shape is the contract in docs/contract.md: fields are only ever added
// within one version.

const viewVersion = 1

// Tone is how a piece of text is coloured: the UI maps it to its theme.
type Tone string

const (
	toneFg      Tone = "fg"
	toneDim     Tone = "dim"
	toneMuted   Tone = "muted"
	toneAccent  Tone = "accent"
	toneGood    Tone = "good"
	toneWarn    Tone = "warn"
	toneBad     Tone = "bad"
	toneCyan    Tone = "cyan"
	toneMagenta Tone = "magenta"
)

type View struct {
	V           int    `json:"v"`
	GeneratedAt string `json:"generated_at"`
	// Ready is false until the first full read of the lanes is in.
	Ready bool `json:"ready"`
	// Refreshing is true while a read of GitHub or the lanes runs.
	Refreshing bool        `json:"refreshing"`
	Header     ViewHeader  `json:"header"`
	Status     StatusLine  `json:"status"`
	Columns    []Column    `json:"columns"`
	Sections   []Section   `json:"sections"`
	Legend     []LegendKey `json:"legend"`
	Marks      []MarkKey   `json:"marks"`
	NewLane    NewLane     `json:"new_lane"`
	// Board are the actions that belong to no row: refresh, new lane, backlog, all worktrees.
	Board []Action `json:"board"`
}

type ViewHeader struct {
	Lanes int `json:"lanes"`
	// NeedsMe counts the lanes whose agent waits for the person; Waiting every
	// row whose status is on the person (an agent, failing checks, a review).
	NeedsMe int `json:"needs_me"`
	Waiting int `json:"waiting"`
	// PRsWithoutLane counts the rows of the "mine" section: pull requests of
	// yours elsewhere, and those that ask your review.
	PRsWithoutLane int `json:"prs_without_lane"`
	// Emulator is the lane the emulator shows, "" when it is free.
	Emulator string `json:"emulator"`
	// Stack is the lane that holds a repo's stack with a hard lease, and why.
	Stack *HeaderStack `json:"stack"`
	// Phone is the phone on the Wi-Fi, when any repo has a phone app.
	Phone           *HeaderPhone `json:"phone"`
	Hidden          int          `json:"hidden"`
	ShowingAll      bool         `json:"showing_all"`
	IntervalSeconds int          `json:"interval_seconds"`
	Sources         []Source     `json:"sources"`
	// Repos are the registered repos, for the UI's repo chips.
	Repos []string `json:"repos"`
}

type HeaderStack struct {
	Lane   string `json:"lane"`
	Reason string `json:"reason"`
}

// HeaderPhone is the header's word on the phone: State is none (no lane sent),
// relay-down, only-this-machine, connected or not-connected.
type HeaderPhone struct {
	State string `json:"state"`
	Lane  string `json:"lane"`
	Text  string `json:"text"`
	Tone  Tone   `json:"tone"`
}

type Source struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Stale bool   `json:"stale"`
	At    string `json:"at"`
}

type StatusLine struct {
	Text string `json:"text"`
	Tone Tone   `json:"tone"`
}

// Column is one column of a section's rows. Chars is its width in a terminal
// (0 takes the rest); a UI with pixels picks its own widths by id.
type Column struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Chars int    `json:"chars"`
}

type Section struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"` // repo | repo-prs | mine
	Title string `json:"title"`
	// Subtitle is a line under the title, "" for none.
	Subtitle string `json:"subtitle"`
	// Meta is the text beside the title: dim counts, and toned parts a UI may
	// draw as pills ("1 waiting for you").
	Meta []Cell `json:"meta,omitempty"`
	// Tracker is where a repo's issues live: github or linear.
	Tracker string `json:"tracker,omitempty"`
	// Parent is the section this one belongs under (a repo's pull requests),
	// and Folded says it starts folded.
	Parent string `json:"parent,omitempty"`
	Folded bool   `json:"folded,omitempty"`
	// Empty is said instead of rows when there are none ("no lanes yet").
	Empty string `json:"empty,omitempty"`
	// Columns, when set, replace the view's for this section's rows.
	Columns []Column `json:"columns,omitempty"`
	Rows    []Row    `json:"rows"`
	// Note is a line after the rows ("+ 3 other worktrees · t shows them").
	Note string `json:"note,omitempty"`
}

// Row is one line of a section. Its ID stays the same across refreshes.
type Row struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // lane | main | worktree | pr | mine | ticket
	// Depth nests the row under the one before it with a smaller depth: its
	// ticket is a sub-issue of that one's.
	Depth int `json:"depth,omitempty"`
	// Path is the checkout's folder and Branch what it has checked out, for a
	// lane, a main checkout and a worktree: a host's own list finds its row by them.
	Path   string `json:"path,omitempty"`
	Branch string `json:"branch,omitempty"`
	// Attention is set when the row wants the person (its agent waits).
	Attention bool            `json:"attention"`
	Cells     map[string]Cell `json:"cells"`
	Marks     []Mark          `json:"marks"`
	// Menu is what enter opens on the row.
	Menu *Menu `json:"menu"`
	// Actions are the row's keys: each runs straight from the list.
	Actions []Action `json:"actions"`
}

// Cell is the text of one column, how it is coloured, and what it means:
// State is a machine word (blocked, pass, stale, …) a UI may draw as an icon.
type Cell struct {
	Text  string `json:"text"`
	Tone  Tone   `json:"tone"`
	Bold  bool   `json:"bold,omitempty"`
	State string `json:"state,omitempty"`
	// Action is the row's action a click on the cell runs, for a cell that is a link.
	Action string `json:"action,omitempty"`
	// On, on a status cell, is whose turn it is: you, lane, ci or others; "" when nobody's.
	On string `json:"on,omitempty"`
	// Health, on a pr cell, is how the pull request itself stands, whatever its lane's
	// agent does; nil when kitt has not read the pull request.
	Health *Health `json:"health,omitempty"`
}

// Health is a pull request's state in a colour, and in a few words why.
type Health struct {
	Text string `json:"text"`
	Tone Tone   `json:"tone"`
}

// Mark is one of a row's markers: up (its dev servers answer), partial (some of
// them), emulator, phone, lease (holds the stack), hosted (a hosted database).
type Mark struct {
	ID    string `json:"id"`
	Glyph string `json:"glyph"`
	Tone  Tone   `json:"tone"`
	Label string `json:"label"`
	// Text is the mark in a word or two, for a UI that writes it out: the
	// apps whose dev servers run ("api, web"), "emulator", "phone", "stack".
	Text string `json:"text,omitempty"`
}

type MarkKey struct {
	Glyph string `json:"glyph"`
	Tone  Tone   `json:"tone"`
	Label string `json:"label"`
}

type Menu struct {
	Title string `json:"title"`
	// Lines say what the row is, under the title.
	Lines []string `json:"lines"`
	// Graph is what the row's ticket and pull request hang together with, nil when nothing.
	Graph *Graph `json:"graph,omitempty"`
	// Kinds are the agent kinds the openings can be had with, and Usual the
	// one they start as; an opening with a Kind is shown only for that kind.
	Kinds   []string `json:"kinds"`
	Usual   string   `json:"usual"`
	Actions []Action `json:"actions"`
}

// Action is one thing to do. A UI shows Label and Detail, runs it with
// `kitt act --action <id> --row <row>` and never builds kitt's arguments itself.
type Action struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
	// Group is "open" for the ways a lane opens, else "".
	Group   string `json:"group,omitempty"`
	Enabled bool   `json:"enabled"`
	// Why says what keeps a disabled action from running.
	Why string `json:"why,omitempty"`
	// Confirm is asked first (y runs it).
	Confirm string `json:"confirm,omitempty"`
	// Ask is a question whose answer goes with the action as --input.
	Ask string `json:"ask,omitempty"`
	// Kind is the agent kind this variant is for; "" fits every kind.
	Kind    string `json:"kind,omitempty"`
	Default bool   `json:"default,omitempty"`
	// Danger marks an action that ends someone's work (a takeover).
	Danger bool `json:"danger,omitempty"`
	// Args is the kitt call behind the action: for kitt act, not for a UI.
	Args []string `json:"args,omitempty"`
}

type LegendKey struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// NewLane is what the new-lane prompt needs: the repos, the one it starts on,
// and what typed text names an issue.
type NewLane struct {
	Repos      []string `json:"repos"`
	Repo       string   `json:"repo"`
	KeyPattern string   `json:"key_pattern"`
	Hint       string   `json:"hint"`
}

// --- what the view is built from ------------------------------------------------

// laneIn is a lane with what its row needs beyond what it is: the ways it
// opens (for its usual agent kind), and another lane's hard lease that keeps it
// off the stack.
type laneIn struct {
	View     LaneView
	Openings []opening
	Chosen   int
	Usual    string
	Blocked  *Lease
	// Ticket is the ticket's status in its tracker, nil when unknown.
	Ticket *ticketState
	// Team is the Linear team's key in a Linear repo, Sheet the newest drawn
	// proof sheet of the lane's ticket.
	Team  string
	Sheet *drawnSheet
	Kin   *ticketKin
}

type viewIn struct {
	Lanes []laneIn
	PRs   []prRow
	// Repos are the registered repo names, in order, and Trackers where each
	// one's issues live (github when unset).
	Repos    []string
	Trackers map[string]string
	// NoStatus are the repos that leave out the ticket status column.
	NoStatus map[string]bool
	// Bases are the repos' base branches.
	Bases map[string]string
	// Mine are your open pull requests no lane holds, Me your GitHub login.
	Mine []minePR
	Me   string
	// Yours are the open tickets assigned to you.
	Yours []yoursIn
	// Phone is the header's phone line, nil when no repo has a phone app.
	Phone *HeaderPhone
	// Kinds are the agent kinds installed (claude first).
	Kinds      []string
	ShowAll    bool
	Ready      bool
	Refreshing bool
	Interval   int
	Status     StatusLine
	Sources    []Source
}

// --- building it ----------------------------------------------------------------

// The lane columns: its icon and ticket (a link; the lane's name when it has
// no ticket), the ticket's status in its tracker, its PR (the number, a
// link), what it waits for, the ticket's title taking the rest of the line,
// its proof, and last the marks as icons (dev servers, emulator, phone,
// stack), as the CLI dashboard ends its rows.
var laneColumns = []Column{
	{"icon", "", 2}, {"ticket", "ticket", 16}, {"state", "", 12}, {"pr", "pr", 7}, {"status", "status", 30},
	{"title", "summary", 0}, {"proof", "proof", 12}, {"marks", "", 8},
}

// A repo's open pull requests, and your pull requests across GitHub: their
// state is in STATUS.
var prColumns = []Column{
	{"icon", "", 2}, {"number", "pr", 7}, {"title", "title", 0}, {"who", "by", 14}, {"status", "status", 30},
}

var mineColumns = []Column{
	{"icon", "", 2}, {"ref", "pr", 22}, {"title", "title", 0}, {"role", "you", 10}, {"status", "status", 30},
}

// ticketColumns puts the ticket and its status in front of a list of pull
// requests, after the icon. The status needs no title: it is a word of its own.
func ticketColumns(cols []Column, status bool) []Column {
	add := []Column{{"ticket", "ticket", 10}}
	if status {
		add = append(add, Column{"state", "", 12})
	}
	return slices.Insert(slices.Clone(cols), 1, add...)
}

// repoColumns are a repo's own lane columns, nil for the usual ones: a repo that
// does not show its tickets' status has no column for it.
func repoColumns(status bool) []Column {
	if status {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(laneColumns), func(c Column) bool { return c.ID == "state" })
}

func buildView(in viewIn) View {
	v := View{
		V: viewVersion, Ready: in.Ready, Refreshing: in.Refreshing, Status: in.Status,
		Columns: laneColumns, Sections: []Section{}, Legend: viewLegend(), Marks: viewMarks(), Board: boardActions(in),
		Header: ViewHeader{ShowingAll: in.ShowAll, IntervalSeconds: in.Interval, Sources: in.Sources, Repos: in.Repos, Phone: in.Phone},
	}
	if v.Header.Sources == nil {
		v.Header.Sources = []Source{}
	}
	if v.Header.Repos == nil {
		v.Header.Repos = []string{}
	}
	if v.Status.Tone == "" {
		v.Status.Tone = toneFg
	}
	v.NewLane = NewLane{Repos: v.Header.Repos, KeyPattern: `^\s*(\d+|[A-Z][A-Z0-9]*-\d+)(\s+\S+)*\s*$`,
		Hint: `an issue number (plus apps, like "412 web"), a ticket (ENG-123), or a name for a session without one`}
	if len(in.Repos) > 0 {
		v.NewLane.Repo = in.Repos[0]
	}

	// Every registered repo has its section, with lanes or without; a repo
	// only lanes name (gone from the list) follows them.
	stack, own := stacksOf(in), yoursOf(in)
	sections := map[string]*Section{}
	hidden := map[string]int{}
	// fams are, by section, what the order of its rows needs, a row each.
	fams := map[string][]famItem{}
	var order []string
	repoSection := func(name string) *Section {
		id := "repo:" + name
		if sec, ok := sections[id]; ok {
			return sec
		}
		tracker := cmp.Or(in.Trackers[name], "github")
		_, hidden := in.NoStatus[name]
		sec := &Section{ID: id, Kind: "repo", Title: name, Tracker: tracker, Columns: repoColumns(!hidden), Rows: []Row{}}
		sections[id] = sec
		order = append(order, id)
		return sec
	}
	for _, name := range in.Repos {
		repoSection(name)
	}
	// put adds a row to a section, with what its place among the others depends on.
	put := func(sec *Section, r Row, it famItem) {
		sec.Rows, fams[sec.ID] = append(sec.Rows, r), append(fams[sec.ID], it)
	}
	var strays []laneIn
	addLane := func(lane laneIn) {
		row, sec := lane.View, repoSection(lane.View.Repo)
		r := laneRow(lane, in.Kinds, sec.Tracker)
		var pr *PR
		if row.Managed && !row.IsMain {
			pr = row.PR
		}
		it := addKin(&r, stack, row.Repo, sec.Tracker, linearID(shownTicket(row, lane.Team)), lane.Kin, pr)
		put(sec, r, it)
	}
	for _, lane := range in.Lanes {
		row := lane.View
		sec := repoSection(row.Repo)
		if !row.Managed {
			v.Header.Hidden++
			hidden[sec.ID]++
		} else {
			v.Header.Lanes++
		}
		if row.Agent == "blocked" || row.Agent == "done" {
			v.Header.NeedsMe++
		}
		if row.InEmulator {
			v.Header.Emulator = row.Name
		}
		if row.Lease != nil && row.Lease.Kind == "hard" {
			v.Header.Stack = &HeaderStack{Lane: row.Name, Reason: row.Lease.Reason}
		}
		if !row.Managed && !in.ShowAll {
			continue
		}
		if row.Managed {
			addLane(lane)
		} else {
			strays = append(strays, lane)
		}
	}
	prsOf := map[string][]Row{}
	prColsOf := map[string][]Column{}
	for _, pr := range in.PRs {
		r := prRowOf(pr, in.Me, in.Trackers[pr.Repo])
		it := addKin(&r, stack, pr.Repo, in.Trackers[pr.Repo], pr.Linked.id(), pr.Kin, pr.PR)
		if own.has(pr) {
			// The lanes have no column for who: said when it is someone else's.
			if kin := r.Cells["kin"].State; pr.PR.Author != "" && pr.PR.Author != in.Me && (kin == "" || kin == "parent") {
				r.Cells["kin"] = Cell{Text: "by " + pr.PR.Author, Tone: toneDim, State: "person"}
			}
			put(repoSection(pr.Repo), r, it)
			continue
		}
		fams["prs:"+pr.Repo] = append(fams["prs:"+pr.Repo], it)
		prsOf[pr.Repo] = append(prsOf[pr.Repo], r)
		prColsOf[pr.Repo] = ticketColumns(prColumns, !in.NoStatus[pr.Repo])
	}
	// Your tickets nothing above shows yet, those only left to close after the
	// others, and last the worktrees that are no lanes.
	mineLeft := slices.Clone(in.Yours)
	slices.SortStableFunc(mineLeft, func(a, b yoursIn) int {
		_, _, x := ticketStatus(a.Kin)
		_, _, y := ticketStatus(b.Kin)
		return cmp.Compare(btoi(x), btoi(y))
	})
	for _, t := range mineLeft {
		if !own.placed[t.Ticket.ID] {
			r := yoursRow(t, in.Kinds)
			it := addKin(&r, stack, t.Repo, "linear", t.Ticket.ID, t.Kin, nil)
			put(repoSection(t.Repo), r, it)
		}
	}
	for _, lane := range strays {
		addLane(lane)
	}
	for _, id := range order {
		sec := sections[id]
		lanes, waiting, prs, tickets := 0, 0, 0, 0
		for _, r := range sec.Rows {
			switch r.Kind {
			case "lane":
				lanes++
			case "pr":
				prs++
			case "ticket":
				if s := r.Cells["state"].State; s != "done" && s != "canceled" {
					tickets++
				}
			}
			if r.Attention {
				waiting++
			}
		}
		v.Header.Waiting += waiting
		sec.Rows = nestRows(id, sec.Rows, fams[id], stack, in, sec.Title)
		counts := []string{plural(lanes, "lane", "lanes")}
		if prs > 0 {
			counts = append(counts, plural(prs, "pull request", "pull requests"))
		}
		if tickets > 0 {
			counts = append(counts, plural(tickets, "ticket", "tickets"))
		}
		sec.Meta = []Cell{{Text: strings.Join(counts, " · "), Tone: toneDim}}
		if waiting > 0 {
			sec.Meta = append(sec.Meta, Cell{Text: fmt.Sprintf("%d waiting for you", waiting), Tone: toneBad})
		}
		if len(sec.Rows) == 0 {
			sec.Meta, sec.Empty = nil, "no lanes yet · n starts one"
		}
		if n := hidden[id]; n > 0 && !in.ShowAll {
			sec.Note = plural(n, "other worktree", "other worktrees") + " · t shows them"
		}
		v.Sections = append(v.Sections, *sec)
		// The repo's open pull requests no lane holds, folded under it.
		if rows := prsOf[sec.Title]; len(rows) > 0 {
			v.Sections = append(v.Sections, Section{ID: "prs:" + sec.Title, Kind: "repo-prs", Parent: id, Folded: true,
				Title: plural(len(rows), "other open pull request", "other open pull requests"), Subtitle: "no lane holds them · enter checks one out",
				Columns: prColsOf[sec.Title], Rows: nestRows("prs:"+sec.Title, rows, fams["prs:"+sec.Title], stack, in, sec.Title)})
		}
	}

	// Your pull requests the repos above do not list, and those that ask your review.
	listed := map[string]bool{}
	for _, p := range in.PRs {
		listed[prKey(p.Repo, p.PR)] = true
	}
	mine := slices.DeleteFunc(slices.Clone(in.Mine), func(m minePR) bool {
		return m.Repo != "" && listed[prKey(m.Repo, m.PR)] && (m.Why != "review" || own.has(prRow{Repo: m.Repo, PR: m.PR, Linked: m.Linked, Kin: m.Kin}))
	})
	v.Header.PRsWithoutLane = len(mine)
	if len(mine) > 0 {
		sec := Section{ID: "mine", Kind: "mine", Title: "pull requests elsewhere", Columns: mineColumns, Rows: []Row{}}
		count := map[string]int{}
		status := false
		for _, m := range mine {
			status = status || !in.NoStatus[m.Repo]
			row := mineRowOf(m, in.Me, in.Trackers[m.Repo])
			if m.Repo != "" {
				// These are of many repos: each says what it hangs together with, none is nested.
				addKin(&row, stack, m.Repo, in.Trackers[m.Repo], m.Linked.id(), m.Kin, m.PR)
			}
			count[m.Why]++
			if row.Attention {
				v.Header.Waiting++
			}
			sec.Rows = append(sec.Rows, row)
		}
		sec.Columns = ticketColumns(mineColumns, status)
		var parts []string
		for _, why := range []string{"author", "assigned"} {
			if count[why] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", count[why], map[string]string{"author": "yours", "assigned": "assigned"}[why]))
			}
		}
		if len(parts) > 0 {
			sec.Meta = append(sec.Meta, Cell{Text: strings.Join(parts, " · "), Tone: toneDim})
		}
		if n := count["review"]; n > 0 {
			sec.Meta = append(sec.Meta, Cell{Text: plural(n, "asks your review", "ask your review"), Tone: toneWarn})
		}
		sec.Subtitle = "yours in other repos, and those that ask your review"
		v.Sections = append(v.Sections, sec)
	}
	return v
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func rowID(row LaneView) string {
	if !row.Managed {
		return "worktree:" + row.Repo + "/" + row.Name
	}
	return "lane:" + row.Repo + "/" + row.Name
}

func laneRow(lane laneIn, kinds []string, tracker string) Row {
	row := lane.View
	r := Row{ID: rowID(row), Kind: "lane", Path: row.Path, Branch: row.Branch, Cells: map[string]Cell{}, Marks: []Mark{}, Actions: []Action{}}
	if row.IsMain {
		r.Kind = "main"
	}
	ticket := shownTicket(row, lane.Team)
	r.Cells["icon"] = laneIcon(row, ticket)
	if !row.Managed {
		r.Kind = "worktree"
		r.Cells["mark"] = Cell{Text: "·", Tone: toneDim, State: "none"}
		r.Cells["name"] = Cell{Text: row.Name, Tone: toneDim}
		r.Cells["title"] = Cell{Text: row.Branch, Tone: toneDim}
		r.Cells["status"] = Cell{Text: "not a lane · a adopts it", Tone: toneDim, State: "wait"}
		r.Actions = []Action{
			{ID: "adopt", Key: "a", Label: "adopt", Detail: "make this worktree a lane", Enabled: true, Args: []string{"adopt", row.Path}},
		}
		r.Menu = &Menu{Title: row.Name, Lines: []string{row.Branch, "not a lane yet: adopt it to work in it"}, Kinds: []string{}, Actions: r.Actions}
		return r
	}
	r.Cells["mark"] = agentMark(row.Agent)
	r.Cells["ticket"] = ticketCell(row, ticket)
	r.Cells["state"] = ticketStateCell(lane.Ticket)
	r.Cells["name"] = Cell{Text: row.Name, Tone: toneFg, Bold: true}
	r.Cells["title"] = Cell{Text: laneSummary(row), Tone: toneDim}
	r.Cells["apps"] = Cell{Text: strings.Join(row.Touched, " · "), Tone: toneCyan}
	r.Cells["agent"] = agentWord(row.Agent)
	r.Cells["git"] = gitWord(row)
	r.Cells["pr"] = prWithHealth(lanePR(row), row.PR)
	r.Cells["proof"] = proofWord(row, lane.Sheet)
	r.Cells["status"] = laneStatus(row)
	r.Attention = r.Cells["status"].State == "me"
	r.Marks = laneMarks(row)
	r.Actions = laneActions(lane, ticket, tracker)
	linkCells(r, map[string]string{"ticket": "issue", "pr": prActionID(tracker), "proof": "proof"})
	r.Menu = laneMenu(lane, kinds, r.Actions)
	return r
}

// linkCells says which action a click on a cell runs, for the cells that name
// something to open (their number is a link) and have the action on the row.
func linkCells(r Row, links map[string]string) {
	for id, action := range links {
		cell, ok := r.Cells[id]
		if !ok {
			continue
		}
		switch id {
		case "ticket":
			// Without a ticket the cell takes one, or is only the lane's name.
			switch cell.State {
			case "none":
				action = "set-ticket"
			case "lane":
				continue
			}
		case "proof":
			// The same column says what an install or the checks came to.
			if !slices.Contains([]string{"pass", "fail", "stale", "sheet"}, cell.State) {
				continue
			}
		}
		if !slices.ContainsFunc(r.Actions, func(a Action) bool { return a.ID == action && a.Enabled }) {
			continue
		}
		cell.Action = action
		r.Cells[id] = cell
	}
}

// laneIcon is the row's kind as an icon (State) with its name (Text): the
// tracker its ticket is on, the main checkout, a review lane, a pull request's.
func laneIcon(row LaneView, ticket *laneTicket) Cell {
	st := row.State
	switch {
	case !row.Managed:
		return Cell{Text: "a worktree, not a lane", Tone: toneDim, State: "worktree"}
	case row.IsMain:
		return Cell{Text: "the main checkout", Tone: toneCyan, State: "main"}
	case st != nil && st.ReviewLane:
		return Cell{Text: "the review lane older kitts kept: x removes it, kitt review gives a PR a lane of its own now", Tone: toneAccent, State: "review"}
	case st != nil && st.Review > 0 && ticket == nil:
		return Cell{Text: "a pull request's lane, without a ticket", Tone: toneAccent, State: "pr"}
	case ticket != nil && ticket.On == "linear":
		return Cell{Text: "a Linear ticket", Tone: toneMagenta, State: "linear"}
	case ticket != nil:
		return Cell{Text: "a GitHub issue", Tone: toneGood, State: "issue"}
	case row.PR != nil:
		return Cell{Text: "a pull request without an issue", Tone: toneDim, State: "pr"}
	}
	return Cell{Text: "a lane without an issue", Tone: toneDim, State: "lane"}
}

// ticketCell is the issue (#412) or Linear ticket (ENG-123) the lane is for.
func ticketCell(row LaneView, ticket *laneTicket) Cell {
	if ticket != nil {
		return Cell{Text: ticket.ID, Tone: toneFg, State: ticket.On}
	}
	// A pull request the tracker has no ticket for says so: the pull request has
	// its own column. Else it is the lane's name (the main checkout, work under
	// a name), cut short.
	if row.Linked != nil && lanePR(row) != nil {
		return noTicketCell
	}
	return Cell{Text: shorten(row.Name, 16), Tone: toneFg, State: "lane"}
}

var noTicketCell = Cell{Text: "no ticket", Tone: toneDim, State: "none"}

// ticketAction is the action that gives a lane, or a pull request, its ticket.
func ticketAction(label string, args ...string) Action {
	return Action{ID: "set-ticket", Label: label, Detail: "type the ticket this is for", Ask: "which ticket is it for?", Enabled: true,
		Args: append([]string{"ticket"}, args...)}
}

// addPRTicket puts a pull request's ticket on its row: the one its tracker has
// for it, "no ticket" when it says so, and nothing while it did not answer.
// repo is "" for one kitt does not know.
func addPRTicket(r *Row, t *linkedTicket, pr *PR, repo, tracker string) {
	switch {
	case t == nil:
		r.Cells["ticket"] = Cell{Text: "", Tone: toneDim, State: "none"}
		r.Cells["state"] = ticketStateCell(nil)
	case !t.known():
		r.Cells["ticket"] = noTicketCell
		r.Cells["state"] = ticketStateCell(nil)
		// On GitHub the pull request's text links its issue: that is written there.
		if repo != "" && tracker == "linear" {
			r.Actions = append(r.Actions, ticketAction("set the ticket", "--pr", fmt.Sprint(pr.Number), "--repo", repo))
		}
	default:
		r.Cells["ticket"] = Cell{Text: t.ID, Tone: toneFg, State: t.On}
		r.Cells["state"] = ticketStateCell(&t.State)
		r.Actions = append(r.Actions, Action{ID: "issue", Key: "l", Label: ticketLabel(t.On), Detail: "open " + t.ID, Enabled: true,
			Args: []string{"open", "--url", t.URL}})
	}
}

func ticketLabel(on string) string {
	if on == "linear" {
		return "ticket in Linear"
	}
	return "issue on GitHub"
}

// linkedLine says a pull request's ticket in its menu, nothing without one.
func linkedLine(t *linkedTicket) []string {
	if !t.known() {
		return nil
	}
	line := strings.TrimSpace(t.ID + " " + t.Title)
	if t.State.Name != "" {
		line += " · " + strings.ToLower(t.State.Name)
	}
	return []string{line}
}

// shorten cuts s to n runes, ending in ….
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// lanePR is the lane's pull request: its branch's, or the one the review
// lane has checked out (a PR, not a ticket: it goes in the PR column).
func lanePR(row LaneView) *PR {
	if row.PR == nil && row.State != nil && row.State.Review > 0 {
		return &PR{Number: row.State.Review, State: "OPEN"}
	}
	return row.PR
}

// laneSummary is what the lane is about, its number in the ticket column.
func laneSummary(row LaneView) string {
	switch {
	case row.State != nil && row.State.Title != "":
		// The number is in the ticket column already.
		title := row.State.Title
		for _, n := range []int{row.State.Issue, row.State.Review} {
			if n > 0 {
				title = strings.TrimPrefix(title, fmt.Sprintf("#%d ", n))
			}
		}
		return title
	case row.PR != nil:
		return row.PR.Title
	case row.IsMain:
		return "the main checkout"
	}
	return row.Branch
}

func agentMark(status string) Cell {
	switch status {
	case "blocked":
		return Cell{Text: "●", Tone: toneBad, State: "blocked"}
	case "done":
		return Cell{Text: "●", Tone: toneGood, State: "done"}
	case "working":
		return Cell{Text: "●", Tone: toneWarn, State: "working"}
	case "idle":
		return Cell{Text: "○", Tone: toneDim, State: "idle"}
	}
	return Cell{Text: "·", Tone: toneDim, State: "none"}
}

func agentWord(status string) Cell {
	switch status {
	case "blocked":
		return Cell{Text: "needs you", Tone: toneBad, State: "blocked", Bold: true}
	case "done":
		return Cell{Text: "finished", Tone: toneGood, State: "done"}
	case "working":
		return Cell{Text: "working", Tone: toneWarn, State: "working"}
	case "idle":
		return Cell{Text: "idle", Tone: toneDim, State: "idle"}
	}
	return Cell{Text: "–", Tone: toneDim, State: "none"}
}

func gitWord(row LaneView) Cell {
	var parts []string
	if row.Dirty > 0 {
		parts = append(parts, fmt.Sprintf("±%d", row.Dirty))
	}
	if row.Behind > 0 && !row.IsMain {
		parts = append(parts, fmt.Sprintf("↓%d", row.Behind))
	}
	cell := Cell{Text: strings.Join(parts, " "), Tone: toneWarn}
	if row.Dirty > 0 {
		cell.Tone, cell.State = toneCyan, "dirty"
	} else if row.Behind > 0 && !row.IsMain {
		cell.State = "behind"
	}
	return cell
}

// prWord is a PR's number, a link to it; State is its state, for a tooltip
// (what it waits for is in the status column).
func prWord(pr *PR) Cell {
	if pr == nil {
		return Cell{Text: "", Tone: toneDim, State: "none"}
	}
	cell := Cell{Text: fmt.Sprintf("#%d", pr.Number), Tone: toneFg, State: "open"}
	switch {
	case pr.State == "MERGED":
		cell.State = "merged"
	case pr.State == "CLOSED":
		cell.State = "closed"
	case pr.Draft:
		cell.State = "draft"
	}
	return cell
}

// prWithHealth is prWord with how the pull request stands. read is the pull
// request as GitHub has it, nil when only its number is known.
func prWithHealth(pr, read *PR) Cell {
	cell := prWord(pr)
	if read != nil {
		h := prHealth(read)
		cell.Health = &h
	}
	return cell
}

func proofWord(row LaneView, sheet *drawnSheet) Cell {
	switch row.Install {
	case "installing":
		return Cell{Text: "installing…", Tone: toneWarn, State: "installing"}
	case "missing":
		return Cell{Text: "no install · i", Tone: toneBad, State: "missing"}
	}
	switch proofText(row) {
	case "proof ✓":
		return Cell{Text: "proof ✓", Tone: toneGood, State: "pass"}
	case "proof ✗":
		return Cell{Text: "proof ✗", Tone: toneBad, State: "fail"}
	case "proof stale":
		return Cell{Text: "proof stale", Tone: toneWarn, State: "stale"}
	case "proof …":
		return Cell{Text: "proving…", Tone: toneWarn, State: "running"}
	}
	if row.State != nil && row.State.Checks != nil {
		cell := Cell{Text: "checks ✓", Tone: toneDim, State: "checks-pass"}
		if len(row.State.Checks.Failed) > 0 {
			cell = Cell{Text: "checks ✗", Tone: toneBad, State: "checks-fail"}
		}
		if row.State.Checks.Tree != row.Tree {
			cell.Text += "?"
			cell.State += "-stale"
		}
		return cell
	}
	// No run on record, but the ticket has a sheet: it outlived the lane it was made in.
	if sheet != nil {
		return Cell{Text: fmt.Sprintf("sheet v%d", sheet.Version), Tone: toneDim, State: "sheet"}
	}
	return Cell{Text: "", Tone: toneDim, State: "none"}
}

func laneMarks(row LaneView) []Mark {
	marks := []Mark{}
	own := func(list []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(name string) bool { return slices.Contains(row.Shared, name) })
	}
	up, down := own(row.Up), own(row.Down)
	switch {
	case len(up) > 0 && len(down) == 0:
		marks = append(marks, Mark{ID: "up", Glyph: "▲", Tone: toneGood, Label: "dev servers running: " + strings.Join(up, ", "), Text: strings.Join(up, ", ")})
	case len(up) > 0:
		marks = append(marks, Mark{ID: "partial", Glyph: "▲", Tone: toneGood, Label: "dev servers running: " + strings.Join(up, ", ") + " · not running: " + strings.Join(down, ", "), Text: strings.Join(up, ", ")})
	}
	if row.InEmulator {
		marks = append(marks, Mark{ID: "emulator", Glyph: "▣", Tone: toneCyan, Label: "the emulator shows this lane", Text: "emulator"})
	}
	if row.OnPhone {
		marks = append(marks, Mark{ID: "phone", Glyph: "◆", Tone: toneMagenta, Label: "the phone is sent this lane", Text: "phone"})
	}
	if row.Lease != nil && row.Lease.Kind == "hard" {
		marks = append(marks, Mark{ID: "lease", Glyph: "⚿", Tone: toneWarn, Label: "holds the stack: " + row.Lease.Reason, Text: "stack"})
	}
	if row.State != nil && row.State.Hosted != nil {
		marks = append(marks, Mark{ID: "hosted", Glyph: "hosted", Tone: toneBad, Label: "runs against a hosted database", Text: "hosted db"})
	}
	return marks
}

// laneActions are a lane's keys, as the TUI dashboard has them.
func laneActions(lane laneIn, ticket *laneTicket, tracker string) []Action {
	row := lane.View
	target := row.Repo + "/" + row.Name
	on := func(id, key, label, detail string, args ...string) Action {
		return Action{ID: id, Key: key, Label: label, Detail: detail, Enabled: true, Args: args}
	}
	off := func(a Action, why string) Action {
		a.Enabled, a.Why = false, why
		return a
	}
	list := []Action{
		on("emulator", "e", "emulator", "point the emulator at the lane's Metro", "emu", target),
		on("phone", "h", "to phone", "send the lane to the phone on the Wi-Fi", "phone", "use", target, "--link"),
		on("browser", "o", "browser", "open the lane's web app in the browser", "open", target),
		on("agent", "g", "agent", "start the lane's agent (on its issue, if it has one)", "agent", target),
		on("install", "i", "install", "install what the lane runs", "setup", target),
		on("up", "u", "up", "start the lane's dev servers on its ports", "up", target),
		on("down", "d", "down", "stop the lane's dev servers", "down", target),
		on("check", "c", "check", "run the repo's checks for the apps the lane touched", "check", target),
		on("proof", "p", "proof", "open the lane's last proof", "proof", "open", target),
		on("remove", "x", "remove", "remove the worktree, its servers and its state", "rm", target),
		on("restore", "w", "reopen in herdr", "open the repo's workspace again, and under it the lanes that were open", "restore", row.Repo),
	}
	// With a sheet, proof opens the sheet: the run's own page stays one step away.
	if lane.Sheet != nil && row.State != nil && row.State.Proof != nil {
		list = append(list, on("proof-run", "", "proof run", "open the page of the lane's last run, not the sheet", "proof", "open", target, "--run"))
	}
	// The ticket and the PR open where the repo's tracker is; their numbers in the row are links to it.
	if ticket != nil {
		switch {
		case ticket.On == "github":
			list = append(list, on("issue", "l", "issue on GitHub", "open "+ticket.ID+" on GitHub", "open", "--ticket", target))
		case ticket.URL != "" || tracker == "linear":
			list = append(list, on("issue", "l", "ticket in Linear", "open "+ticket.ID+" in Linear", "open", "--ticket", target))
		}
	}
	if ownTicket(row.State) == nil && !row.IsMain {
		list = append(list, ticketAction("set the ticket", "--lane", target))
	}
	if pr := lanePR(row); pr != nil {
		list = append(list, prLinks(pr, row.Repo, tracker, "L", "PR ")...)
	}
	for i := range list {
		a := &list[i]
		switch a.ID {
		case "proof":
			switch {
			case lane.Sheet != nil:
				a.Label, a.Detail = "proof sheet", fmt.Sprintf("open the ticket's proof sheet, v%d", lane.Sheet.Version)
				if row.State != nil && lane.Sheet.olderThan(row.State.Proof) {
					a.Detail += ", drawn before the last run"
				}
			case row.State == nil || row.State.Proof == nil:
				*a = off(*a, row.Name+" has no proof yet")
			}
		case "remove":
			if row.IsMain {
				*a = off(*a, "the main checkout is not removed")
			} else {
				a.Confirm = "remove " + row.Name + "?"
				a.Danger = true
			}
		case "install":
			if row.Install == "installing" {
				*a = off(*a, "an install runs already")
			}
		case "down":
			if len(row.Up) == 0 {
				*a = off(*a, "no dev server of "+row.Name+" answers")
			}
		}
	}
	return list
}

// laneMenu is what enter opens on a lane: the ways it opens (each agent kind's
// wording), then its keys.
func laneMenu(lane laneIn, kinds []string, keys []Action) *Menu {
	row := lane.View
	usual := lane.Usual
	if usual == "" {
		usual = kindClaude
	}
	menu := &Menu{Title: row.Name, Lines: laneLines(row), Kinds: kinds, Usual: usual}
	if menu.Kinds == nil {
		menu.Kinds = []string{}
	}
	menu.Actions = openingActions(lane.Openings, lane.Chosen, usual, kinds)
	menu.Actions = append(menu.Actions, keys...)
	return menu
}

// openingActions turns the openings into actions: one per opening that starts
// no agent, one per opening and agent kind for those that do.
func openingActions(list []opening, chosen int, usual string, kinds []string) []Action {
	if len(kinds) == 0 {
		kinds = []string{usual}
	}
	if !slices.Contains(kinds, usual) {
		kinds = append([]string{usual}, kinds...)
	}
	var out []Action
	for i, o := range list {
		key := ""
		if i < 9 {
			key = fmt.Sprint(i + 1)
		}
		danger := strings.HasPrefix(o.label, "take over the stack")
		if !startsAgent(o) {
			a := Action{ID: fmt.Sprintf("open:%d", i), Key: key, Label: o.label, Detail: o.hint, Group: "open",
				Enabled: true, Default: i == chosen, Danger: danger, Args: o.args}
			if o.ask {
				a.Ask = "what is Claude to do?"
			}
			out = append(out, a)
			continue
		}
		for _, kind := range kinds {
			variant := forKind([]opening{o}, kind, usual)[0]
			a := Action{ID: fmt.Sprintf("open:%d:%s", i, kind), Key: key, Label: variant.label, Detail: variant.hint, Group: "open",
				Enabled: true, Default: i == chosen, Kind: kind, Danger: danger, Args: variant.args}
			if o.ask {
				a.Ask = "what is " + agentLabel(kind) + " to do?"
			}
			out = append(out, a)
		}
	}
	return out
}

// laneLines say what a lane is, under its menu's title.
func laneLines(row LaneView) []string {
	lines := []string{laneTitle(row)}
	facts := []string{row.Branch}
	if row.PR != nil {
		facts = append(facts, prText(row))
	}
	if text := proofText(row); text != "-" {
		facts = append(facts, text)
	}
	if len(row.Up) > 0 {
		facts = append(facts, "up: "+strings.Join(row.Up, ", "))
	}
	lines = append(lines, strings.Join(facts, " · "))
	if lane := row.Lease; lane != nil && lane.Kind == "hard" {
		lines = append(lines, "holds the stack: "+lane.Reason)
	}
	return lines
}

func prRowOf(pr prRow, me, tracker string) Row {
	number := fmt.Sprint(pr.PR.Number)
	r := Row{ID: "pr:" + pr.Repo + "#" + number, Kind: "pr", Cells: map[string]Cell{}, Marks: []Mark{}}
	r.Cells["mark"] = Cell{Text: "◦", Tone: toneDim, State: "pr"}
	r.Cells["icon"] = Cell{Text: "a pull request", Tone: toneDim, State: "pr"}
	r.Cells["number"] = Cell{Text: "#" + number, Tone: toneFg, Bold: true}
	r.Cells["who"] = Cell{Text: pr.PR.Author, Tone: toneDim, State: "person"}
	r.Cells["title"] = Cell{Text: pr.PR.Title, Tone: toneFg}
	r.Cells["branch"] = Cell{Text: pr.PR.Branch, Tone: toneDim}
	r.Cells["pr"] = prWithHealth(pr.PR, pr.PR)
	r.Cells["status"] = prStatus(pr.PR, me, me != "" && pr.PR.Author == me)
	r.Attention = r.Cells["status"].State == "me"
	r.Actions = prActions(pr.PR, pr.Repo, "", tracker)
	addPRTicket(&r, pr.Linked, pr.PR, pr.Repo, tracker)
	linkCells(r, map[string]string{"ticket": "issue", "number": prActionID(tracker), "pr": prActionID(tracker)})
	lines := []string{pr.PR.Title, pr.PR.Branch + " · " + prText(LaneView{PR: pr.PR})}
	if pr.PR.Author != "" {
		lines[1] += " · by " + pr.PR.Author
	}
	lines = append(lines, linkedLine(pr.Linked)...)
	r.Menu = &Menu{Title: "#" + number, Lines: lines, Kinds: []string{}, Actions: r.Actions}
	return r
}

// mineRowOf is one of your pull requests: where it is open, why it is yours,
// and what it waits for.
func mineRowOf(m minePR, me, tracker string) Row {
	pr := m.PR
	number := fmt.Sprint(pr.Number)
	// Where it is open: the repo's kitt name, else its GitHub name (your own
	// repos without your name in front).
	where := pr.Repo
	if owner, name, ok := strings.Cut(pr.Repo, "/"); ok && me != "" && strings.EqualFold(owner, me) {
		where = name
	}
	where = cmp.Or(m.Repo, where)
	r := Row{ID: "mine:" + pr.Repo + "#" + number, Kind: "mine", Cells: map[string]Cell{}, Marks: []Mark{}}
	r.Cells["mark"] = Cell{Text: "◦", Tone: toneDim, State: "pr"}
	r.Cells["icon"] = Cell{Text: "your pull request", Tone: toneDim, State: "pr"}
	role := Cell{Text: "yours", Tone: toneDim, State: "author"}
	switch m.Why {
	case "assigned":
		role = Cell{Text: "assigned", Tone: toneFg, State: "assigned"}
	case "review":
		role = Cell{Text: "review", Tone: toneAccent, State: "review"}
		r.Cells["icon"] = Cell{Text: "a pull request that asks your review", Tone: toneAccent, State: "review"}
	}
	r.Cells["ref"] = Cell{Text: where + "#" + number, Tone: toneFg, State: map[bool]string{true: "kitt", false: "github"}[m.Repo != ""]}
	r.Cells["role"] = role
	r.Cells["who"] = Cell{Text: pr.Author, Tone: toneDim, State: "person"}
	r.Cells["title"] = Cell{Text: pr.Title, Tone: toneFg}
	r.Cells["pr"] = prWithHealth(pr, pr)
	r.Cells["status"] = prStatus(pr, me, m.Why != "review")
	r.Attention = r.Cells["status"].State == "me"
	r.Actions = prActions(pr, m.Repo, pr.Repo, tracker)
	addPRTicket(&r, m.Linked, pr, m.Repo, tracker)
	linkCells(r, map[string]string{"ticket": "issue", "ref": prActionID(tracker), "pr": prActionID(tracker)})
	lines := []string{pr.Title, pr.Repo + " · " + pr.Branch}
	if m.Why == "review" && pr.Author != "" {
		lines[1] += " · by " + pr.Author
	}
	lines = append(lines, linkedLine(m.Linked)...)
	if m.Repo == "" {
		lines = append(lines, "kitt does not know this repo: kitt repo add makes lanes of it")
	}
	r.Menu = &Menu{Title: where + "#" + number, Lines: lines, Kinds: []string{}, Actions: r.Actions}
	return r
}

// prActions are what a PR row offers: a lane of it, a review lane, its page.
// A PR of a repo kitt does not know only opens on GitHub.
func prActions(pr *PR, repo, slug, tracker string) []Action {
	number := fmt.Sprint(pr.Number)
	if repo == "" {
		return []Action{{ID: "github", Key: "o", Label: "on GitHub", Detail: "open #" + number + " on GitHub", Enabled: true,
			Args: []string{"open", "--pr", number, "--gh", slug}}}
	}
	return append([]Action{
		{ID: "checkout", Key: "enter", Label: "open it in a lane", Detail: "its branch in a lane of its own, about the apps it touches; its lane when it has one", Enabled: true,
			Args: []string{"pr", number, "--repo", repo, "--focus"}},
		{ID: "review", Key: "v", Label: "try it out", Detail: "its lane, with its servers up and the phone's code", Enabled: true,
			Args: []string{"review", number, "--repo", repo, "--focus"}},
	}, prLinks(pr, repo, tracker, "o", "")...)
}

// prActionID is the action that opens a pull request where the repo's tracker
// is: what a click on its number runs.
func prActionID(tracker string) string {
	if tracker == "linear" {
		return "linear-pr"
	}
	return "github"
}

// prLinks are the ways to a pull request's page: where the repo's tracker is,
// on key, and in a Linear repo GitHub's page as the second one. what goes
// before the place in the label.
func prLinks(pr *PR, repo, tracker, key, what string) []Action {
	number := fmt.Sprint(pr.Number)
	github := Action{ID: "github", Key: key, Label: what + "on GitHub", Detail: "open #" + number + " on GitHub", Enabled: true,
		Args: []string{"open", "--pr", number, "--repo", repo}}
	if tracker != "linear" {
		return []Action{github}
	}
	github.Key, github.Args = "", append(github.Args, "--github")
	return []Action{
		{ID: "linear-pr", Key: key, Label: what + "in Linear", Detail: "open #" + number + " on its Linear review page", Enabled: true,
			Args: []string{"open", "--pr", number, "--repo", repo}},
		github,
	}
}

func boardActions(in viewIn) []Action {
	all := Action{ID: "all", Key: "t", Label: "all worktrees", Detail: "show the worktrees that are not lanes", Enabled: true}
	if in.ShowAll {
		all.Label, all.Detail = "lanes only", "hide the worktrees that are not lanes"
	}
	return []Action{
		{ID: "refresh", Key: "r", Label: "refresh", Detail: "read the lanes and GitHub again", Enabled: true},
		{ID: "new", Key: "n", Label: "new", Detail: "a new lane: an issue, a ticket or a name", Enabled: len(in.Repos) > 0, Why: whyNoRepos(in)},
		{ID: "backlog", Key: "b", Label: "backlog", Detail: "the repo's open issues", Enabled: len(in.Repos) > 0, Why: whyNoRepos(in)},
		all,
	}
}

func whyNoRepos(in viewIn) string {
	if len(in.Repos) > 0 {
		return ""
	}
	return "no repo registered: kitt repo add, or Settings"
}

func viewLegend() []LegendKey {
	return []LegendKey{
		{"enter", "open"}, {"e", "emulator"}, {"h", "phone"}, {"o", "browser"}, {"g", "agent"}, {"i", "install"}, {"u", "up"},
		{"d", "down"}, {"c", "check"}, {"p", "proof"}, {"l", "ticket"}, {"L", "PR"}, {"x", "remove"}, {"n", "new"}, {"b", "backlog"}, {"t", "all"}, {"w", "reopen"}, {"r", "refresh"}, {",", "settings"},
	}
}

func viewMarks() []MarkKey {
	return []MarkKey{
		{"▲", toneGood, "dev servers up"}, {"▣", toneCyan, "in the emulator"}, {"◆", toneMagenta, "on the phone"}, {"⚿", toneWarn, "holds the stack"},
	}
}

// phoneHeader is the header's phone line, as the TUI's phoneLine says it.
func phoneHeader(device *DeviceState) *HeaderPhone {
	switch {
	case device == nil:
		return &HeaderPhone{State: "none", Text: "phone: h sends a lane", Tone: toneDim}
	case !relayRunning(device):
		return &HeaderPhone{State: "relay-down", Lane: device.Name, Text: "relay down: h again", Tone: toneWarn}
	case device.Open > 0 && device.fromHere():
		return &HeaderPhone{State: "only-this-machine", Lane: device.Name,
			Text: fmt.Sprintf("only this machine connected: open %s:%d on the phone", device.Host, device.Port), Tone: toneWarn}
	case device.Open > 0:
		return &HeaderPhone{State: "connected", Lane: device.Name, Text: "connected (" + device.Addr + ")", Tone: toneGood}
	default:
		return &HeaderPhone{State: "not-connected", Lane: device.Name, Text: fmt.Sprintf("not connected: open %s:%d", device.Host, device.Port), Tone: toneWarn}
	}
}
