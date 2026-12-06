package main

import (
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
	Lanes          int `json:"lanes"`
	NeedsMe        int `json:"needs_me"`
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
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Subtitle is a line under the title, "" for none.
	Subtitle string `json:"subtitle"`
	// Columns, when set, replace the view's for this section's rows.
	Columns []Column `json:"columns,omitempty"`
	Rows    []Row    `json:"rows"`
	// Note is a line after the rows ("+ 3 other worktrees · t shows them").
	Note string `json:"note,omitempty"`
}

// Row is one line of a section. Its ID stays the same across refreshes.
type Row struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // lane | main | worktree | pr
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
}

// Mark is one of a row's markers: up (its dev servers answer), partial (some of
// them), emulator, phone, lease (holds the stack), hosted (a hosted database).
type Mark struct {
	ID    string `json:"id"`
	Glyph string `json:"glyph"`
	Tone  Tone   `json:"tone"`
	Label string `json:"label"`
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
}

type viewIn struct {
	Lanes []laneIn
	PRs   []prRow
	// Repos are the registered repo names, in order.
	Repos []string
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

var laneColumns = []Column{
	{"mark", "", 1}, {"name", "lane", 26}, {"title", "what", 0}, {"apps", "apps", 14},
	{"agent", "agent", 10}, {"git", "git", 10}, {"pr", "pr", 13}, {"proof", "proof", 12},
}

var prColumns = []Column{
	{"mark", "", 1}, {"number", "pr", 6}, {"title", "title", 0}, {"branch", "branch", 34}, {"pr", "checks", 13},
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

	sections := map[string]*Section{}
	var order []string
	for _, lane := range in.Lanes {
		row := lane.View
		if !row.Managed {
			v.Header.Hidden++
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
		id := "repo:" + row.Repo
		sec, ok := sections[id]
		if !ok {
			sec = &Section{ID: id, Kind: "repo", Title: row.Repo, Rows: []Row{}}
			sections[id] = sec
			order = append(order, id)
		}
		if !row.Managed && !in.ShowAll {
			continue
		}
		sec.Rows = append(sec.Rows, laneRow(lane, in.Kinds))
	}
	for _, id := range order {
		v.Sections = append(v.Sections, *sections[id])
	}
	if v.Header.Hidden > 0 && !in.ShowAll && len(v.Sections) > 0 {
		v.Sections[len(v.Sections)-1].Note = plural(v.Header.Hidden, "other worktree", "other worktrees") + " · t shows them"
	}

	v.Header.PRsWithoutLane = len(in.PRs)
	if len(in.PRs) > 0 {
		sec := Section{ID: "prs", Kind: "prs", Title: "open pull requests", Subtitle: "enter checks one out as a lane",
			Columns: prColumns, Rows: []Row{}}
		for _, pr := range in.PRs {
			sec.Rows = append(sec.Rows, prRowOf(pr))
		}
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

func laneRow(lane laneIn, kinds []string) Row {
	row := lane.View
	r := Row{ID: rowID(row), Kind: "lane", Cells: map[string]Cell{}, Marks: []Mark{}, Actions: []Action{}}
	if row.IsMain {
		r.Kind = "main"
	}
	if !row.Managed {
		r.Kind = "worktree"
		r.Cells["mark"] = Cell{Text: "·", Tone: toneDim, State: "none"}
		r.Cells["name"] = Cell{Text: row.Name, Tone: toneDim}
		r.Cells["title"] = Cell{Text: row.Branch + " · not a lane", Tone: toneDim}
		r.Actions = []Action{
			{ID: "adopt", Key: "a", Label: "adopt", Detail: "make this worktree a lane", Enabled: true, Args: []string{"adopt", row.Path}},
		}
		r.Menu = &Menu{Title: row.Name, Lines: []string{row.Branch, "not a lane yet: adopt it to work in it"}, Kinds: []string{}, Actions: r.Actions}
		return r
	}
	r.Attention = row.Agent == "blocked" || row.Agent == "done"
	r.Cells["mark"] = agentMark(row.Agent)
	r.Cells["name"] = Cell{Text: row.Name, Tone: toneFg, Bold: true}
	r.Cells["title"] = Cell{Text: laneTitle(row), Tone: toneDim}
	r.Cells["apps"] = Cell{Text: strings.Join(row.Touched, " · "), Tone: toneCyan}
	r.Cells["agent"] = agentWord(row.Agent)
	r.Cells["git"] = gitWord(row)
	r.Cells["pr"] = prWord(row.PR)
	r.Cells["proof"] = proofWord(row)
	r.Marks = laneMarks(row)
	r.Actions = laneActions(lane)
	r.Menu = laneMenu(lane, kinds, r.Actions)
	return r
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

func prWord(pr *PR) Cell {
	if pr == nil {
		return Cell{Text: "", Tone: toneDim, State: "none"}
	}
	text := prText(LaneView{PR: pr})
	switch {
	case pr.State == "MERGED":
		return Cell{Text: text, Tone: toneMagenta, State: "merged"}
	case pr.State == "CLOSED":
		return Cell{Text: text, Tone: toneDim, State: "closed"}
	case pr.Checks == "fail":
		return Cell{Text: text, Tone: toneBad, State: "fail"}
	case pr.Checks == "running":
		return Cell{Text: text, Tone: toneWarn, State: "running"}
	case pr.Checks == "pass":
		return Cell{Text: text, Tone: toneGood, State: "pass"}
	}
	return Cell{Text: text, Tone: toneGood, State: "open"}
}

func proofWord(row LaneView) Cell {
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
	return Cell{Text: "", Tone: toneDim, State: "none"}
}

func laneMarks(row LaneView) []Mark {
	marks := []Mark{}
	switch {
	case len(row.Up) > 0 && len(row.Down) == 0:
		marks = append(marks, Mark{"up", "▲", toneGood, "dev servers up: " + strings.Join(row.Up, ", ")})
	case len(row.Up) > 0:
		marks = append(marks, Mark{"partial", "▲", toneWarn, "up: " + strings.Join(row.Up, ", ") + " · down: " + strings.Join(row.Down, ", ")})
	}
	if row.InEmulator {
		marks = append(marks, Mark{"emulator", "▣", toneCyan, "in the emulator"})
	}
	if row.OnPhone {
		marks = append(marks, Mark{"phone", "◆", toneMagenta, "on the phone"})
	}
	if row.Lease != nil && row.Lease.Kind == "hard" {
		marks = append(marks, Mark{"lease", "⚿", toneWarn, "holds the stack: " + row.Lease.Reason})
	}
	if row.State != nil && row.State.Hosted != nil {
		marks = append(marks, Mark{"hosted", "hosted", toneBad, "runs against a hosted database"})
	}
	return marks
}

// laneActions are a lane's keys, as the TUI dashboard has them.
func laneActions(lane laneIn) []Action {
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
	}
	for i := range list {
		a := &list[i]
		switch a.ID {
		case "proof":
			if row.State == nil || row.State.Proof == nil {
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

func prRowOf(pr prRow) Row {
	number := fmt.Sprint(pr.PR.Number)
	r := Row{ID: "pr:" + pr.Repo + "#" + number, Kind: "pr", Cells: map[string]Cell{}, Marks: []Mark{}}
	r.Cells["mark"] = Cell{Text: "◦", Tone: toneDim, State: "pr"}
	r.Cells["number"] = Cell{Text: "#" + number, Tone: toneFg, Bold: true}
	r.Cells["title"] = Cell{Text: pr.PR.Title, Tone: toneFg}
	r.Cells["branch"] = Cell{Text: pr.PR.Branch, Tone: toneDim}
	r.Cells["pr"] = prWord(pr.PR)
	if pr.PR.Draft {
		r.Cells["pr"] = Cell{Text: strings.TrimSpace(r.Cells["pr"].Text + " draft"), Tone: toneDim, State: "draft"}
	}
	r.Actions = []Action{
		{ID: "checkout", Key: "enter", Label: "check it out as a lane", Detail: "fetch its branch into a lane about the apps it touches", Enabled: true,
			Args: []string{"pr", number, "--repo", pr.Repo}},
		{ID: "review", Key: "v", Label: "review it", Detail: "check it out in the repo's review lane, its servers running", Enabled: true,
			Args: []string{"review", number, "--repo", pr.Repo}},
		{ID: "github", Key: "o", Label: "on GitHub", Detail: "open the pull request in the browser", Enabled: true,
			Args: []string{"open", "--pr", number, "--repo", pr.Repo}},
	}
	lines := []string{pr.PR.Title, pr.PR.Branch + " · " + prText(LaneView{PR: pr.PR})}
	if pr.PR.Author != "" {
		lines[1] += " · by " + pr.PR.Author
	}
	r.Menu = &Menu{Title: "#" + number, Lines: lines, Kinds: []string{}, Actions: r.Actions}
	return r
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
		{"d", "down"}, {"c", "check"}, {"p", "proof"}, {"x", "remove"}, {"n", "new"}, {"b", "backlog"}, {"t", "all"}, {"r", "refresh"}, {",", "settings"},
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
