package main

import (
	"cmp"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The dashboard: one row per lane, the few facts that decide what to do next,
// and one key to go into a lane (its chat in herdr, its app in the emulator).

var (
	dim     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	bold    = lipgloss.NewStyle().Bold(true)
	red     = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	green   = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	yellow  = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	cyan    = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	magenta = lipgloss.NewStyle().Foreground(lipgloss.Color("13"))
	accent  = lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true)
)

// prRow is an open pull request that has no lane yet.
type prRow struct {
	Repo string
	PR   *PR
	// Linked is its ticket, as on LaneView, and Kin what that hangs together with.
	Linked *linkedTicket
	Kin    *ticketKin
	// Depth and Head are its place among the others (familyOrder): Head is the
	// parent ticket whose line comes before this row.
	Depth int
	Head  *kinTicket
	Under *PR
}

type dash struct {
	rows    []LaneView
	prs     []prRow
	cursor  int
	showAll bool
	width   int
	height  int
	loaded  bool

	note   string
	noteAt time.Time
	busy   string

	// mode is "", "new", "how", "prompt", "phone", "remove" or "force".
	mode  string
	input string
	// phone is what the phone window shows: the lane, and how a phone loads it.
	phone phoneMsg
	// A lane is opened in steps: which one (pending, under a title that says
	// whether it is made or gone into), how it opens (choice, an index into
	// openings), and where the agent is to be told something, the prompt.
	pending  string
	title    string
	openings []opening
	choice   int
	// made are the openings for the lane's usual agent kind; kind is the one
	// chosen with tab, which the openings are worded for (dash_agent.go).
	made        []opening
	kind, usual string
	// held is the lane a refused removal named, and why it was refused.
	held   string
	reason string

	// backlog is a repo's open issues, shown in place of the lanes while it is open.
	backlog backlog

	// device is the phone on the Wi-Fi, when a lane was sent to it; phoneApp says
	// whether any repo has a phone app, which is when the phone is shown at all.
	device   *DeviceState
	phoneApp bool
	// tickets are the lanes' ticket states in their tracker, by lane.
	tickets map[string]ticketState
}

type (
	tickMsg time.Time
	rowsMsg struct {
		lanes    []LaneView
		prs      []prRow
		device   *DeviceState
		phoneApp bool
		tickets  map[string]ticketState
	}
	doneMsg string
	// phoneMsg is a lane sent to the phone: the link the phone opens, whether it is
	// there already (then it reloads by itself), and what may keep it from working.
	phoneMsg struct {
		lane      string
		link      string
		connected bool
		notes     []string
	}
)

func cmdDash(args []string) error {
	_, opts := flags(args, "workspace")
	if opts["workspace"] != "" {
		return dashWorkspace()
	}
	if len(loadGlobal().Repos) == 0 {
		return fail("no repos registered: run `kitt repo add` inside a repo first")
	}
	_, err := tea.NewProgram(dash{}, tea.WithAltScreen()).Run()
	return err
}

// dashWorkspace opens the dashboard as its own herdr workspace.
func dashWorkspace() error {
	if !hasHerdr() {
		return fail("herdr is not running")
	}
	// The pane inherits herdr's environment, which may predate kitt on PATH: name the binary.
	exe, _ := os.Executable()
	id, err := herdrNow().dash(exe)
	if err != nil {
		return err
	}
	fmt.Printf("dashboard is workspace %s (\"kitt\")\n", id)
	return nil
}

func load() tea.Msg {
	lanes := views(true)
	hasLane := map[string]bool{}
	for _, lane := range lanes {
		if lane.Managed {
			hasLane[lane.Repo+"\x00"+lane.Branch] = true
		}
	}
	var prs []prRow
	for _, repo := range loadGlobal().Repos {
		for _, pr := range openPRsOf(repo.Path, 45*time.Second) {
			if !hasLane[repo.Name+"\x00"+pr.Branch] {
				prs = append(prs, prRow{Repo: repo.Name, PR: pr})
			}
		}
	}
	repos := loadGlobal().Repos
	links, shown, trackers, bases := map[string]linkRepo{}, map[string]bool{}, map[string]string{}, map[string]string{}
	for _, repo := range repos {
		cfg := loadRepoConfig(repo.Path, "")
		tracker := cfg.Tracker
		bases[repo.Name] = cfg.Base
		links[repo.Name] = linkRepo{tracker.linearTeam(), repo.Path}
		shown[repo.Name], trackers[repo.Name] = tracker.showStatus(), cmp.Or(tracker.Kind, "github")
	}
	of := make([]*LaneView, len(lanes))
	for i := range lanes {
		of[i] = &lanes[i]
	}
	fillLinked(links, of, prs, nil)
	items := make([]laneIn, len(lanes))
	for i, lane := range lanes {
		items[i].View, items[i].Team = lane, links[lane.Repo].team
	}
	fillKin(links, items, prs, nil, nil)
	prs = nestPRs(viewIn{Lanes: items, PRs: prs, Bases: bases})
	fillTicketStates(items, repos, shown, trackers)
	tickets := map[string]ticketState{}
	for _, item := range items {
		if item.Ticket != nil {
			tickets[item.View.key()] = *item.Ticket
		}
	}
	for i := range prs {
		if !shown[prs[i].Repo] && prs[i].Linked.known() {
			prs[i].Linked.State = ticketState{}
		}
	}
	phoneApp := false
	for _, repo := range loadGlobal().Repos {
		phoneApp = phoneApp || loadRepoConfig(repo.Path, "").expo() != nil
	}
	return rowsMsg{lanes: lanes, prs: prs, device: loadState().Device, phoneApp: phoneApp, tickets: tickets}
}

func tick() tea.Cmd {
	return tea.Tick(4*time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (d dash) Init() tea.Cmd { return tea.Batch(load, tick()) }

// self runs another kitt command as its own process: its output would tear the
// screen if it printed here. The last line it says becomes the note.
func self(args ...string) tea.Cmd {
	return func() tea.Msg {
		exe, _ := os.Executable()
		out, err := exec.Command(exe, args...).CombinedOutput()
		lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "")), "\n")
		last := lines[len(lines)-1]
		if err != nil && last == "" {
			last = err.Error()
		}
		return doneMsg(last)
	}
}

// phoneFor sends a lane to the phone, as its own process like the rest, and
// brings back whether the phone is there (the line before last) and the link
// it opens (the last).
func phoneFor(name, target string) tea.Cmd {
	return func() tea.Msg {
		exe, _ := os.Executable()
		out, err := exec.Command(exe, "phone", "use", target, "--link").CombinedOutput()
		lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r", "")), "\n")
		last := lines[len(lines)-1]
		if err != nil {
			if last == "" {
				last = err.Error()
			}
			return doneMsg(last)
		}
		msg := phoneMsg{lane: name, link: last}
		if len(lines) > 1 {
			msg.connected = strings.TrimSpace(lines[len(lines)-2]) == "true"
		}
		for _, line := range lines[:max(0, len(lines)-2)] {
			if note, ok := strings.CutPrefix(strings.TrimSpace(line), "note"); ok {
				msg.notes = append(msg.notes, strings.TrimSpace(note))
			}
		}
		return msg
	}
}

func (d dash) visible() []LaneView {
	var rows []LaneView
	for _, row := range d.rows {
		if row.Managed || d.showAll {
			rows = append(rows, row)
		}
	}
	return rows
}

func (d dash) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		d.width, d.height = msg.Width, msg.Height
		return d, nil

	case tickMsg:
		return d, tea.Batch(load, tick())

	case rowsMsg:
		d.rows, d.prs, d.loaded = msg.lanes, msg.prs, true
		d.device, d.phoneApp, d.tickets = msg.device, msg.phoneApp, msg.tickets
		if count := len(d.visible()) + len(d.prs); d.cursor >= count {
			d.cursor = max(0, count-1)
		}
		return d, nil

	case issuesMsg:
		if msg.repo == d.backlog.repo {
			d.backlog.issues, d.backlog.failed, d.backlog.loaded = msg.issues, msg.failed, true
			d.backlog.state, d.backlog.team = msg.state, msg.team
			d.backlog.cursor = min(d.backlog.cursor, max(0, len(d.shownIssues())-1))
			return d, d.backlog.lookSoon()
		}
		return d, nil

	case lookMsg:
		return d.look(msg)

	case foundMsg:
		return d.takeFound(msg), nil

	case doneMsg:
		d.busy, d.note, d.noteAt = "", string(msg), time.Now()
		// A removal kitt refused holds unsaved work: ask a second time, differently.
		if text := string(msg); d.held != "" && strings.Contains(text, "--force") {
			d.mode, d.reason = "force", strings.TrimPrefix(strings.Split(text, " (pass --force")[0], "kitt: ")
		} else {
			d.held = ""
		}
		return d, load

	case phoneMsg:
		if msg.connected {
			// The phone is there: it reloads on the lane by itself, no code to scan.
			d.busy, d.note, d.noteAt = "", "phone → "+msg.lane+" (reloading)", time.Now()
			return d, load
		}
		d.busy, d.mode, d.phone = "", "phone", msg
		return d, load

	case tea.KeyMsg:
		if d.mode == "phone" {
			// Any key closes the window: the Metro behind it keeps running.
			d.mode = ""
			return d, nil
		}
		if d.mode != "" {
			return d.typed(msg)
		}
		if d.backlog.open {
			return d.backlogKey(msg)
		}
		return d.pressed(msg)
	}
	return d, nil
}

func (d dash) pressed(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := d.visible()
	var row *LaneView
	if d.cursor < len(rows) {
		row = &rows[d.cursor]
	}
	say := func(text string) (tea.Model, tea.Cmd) {
		d.note, d.noteAt = text, time.Now()
		return d, nil
	}
	start := func(what string, args ...string) (tea.Model, tea.Cmd) {
		d.busy = what
		return d, self(args...)
	}

	switch msg.String() {
	case "q", "ctrl+c":
		return d, tea.Quit
	case "up", "k":
		d.cursor = max(0, d.cursor-1)
	case "down", "j":
		d.cursor = min(len(rows)+len(d.prs)-1, d.cursor+1)
	case "r":
		return d, load
	case "t":
		d.showAll = !d.showAll
		d.cursor = 0
	case "n":
		d.mode, d.input = "new", ""
	case "b":
		return d.openBacklog(d.repoAtCursor())
	case "w":
		// herdr closes a repo's lanes with the repo's own workspace: this opens them again.
		if repo := d.repoAtCursor(); repo != "" {
			return start("reopening "+repo+" in "+herdrName(), "restore", repo)
		}
		return d, nil
	}
	// An open pull request: enter checks it out as a lane, o shows its page.
	if at := d.cursor - len(rows); row == nil && at >= 0 && at < len(d.prs) {
		pr := d.prs[at]
		number := fmt.Sprint(pr.PR.Number)
		switch msg.String() {
		case "enter":
			return start("checking out PR #"+number, "pr", number, "--repo", pr.Repo)
		case "o":
			return start("opening PR #"+number, "open", "--pr", number, "--repo", pr.Repo)
		case "l":
			if !pr.Linked.known() {
				return say("PR #" + number + " has no ticket")
			}
			return start("opening "+pr.Linked.ID, "open", "--url", pr.Linked.URL)
		case "e", "g", "h", "i", "u", "d", "c", "p", "L", "a", "x":
			return say("PR #" + number + " has no lane yet: enter checks it out")
		}
		return d, nil
	}
	if row == nil {
		return d, nil
	}
	target := row.Repo + "/" + row.Name

	switch msg.String() {
	case "enter":
		if !row.Managed {
			return say(row.Name + " is not a lane yet: press a to adopt it")
		}
		// How it opens is asked first, by what the lane has running already.
		d.mode, d.pending, d.title = "how", row.Name, "open "
		cfg := loadRepoConfig(row.Main, row.Path)
		list, chosen := laneOpenings(*row, cfg, blockingLease(row.Repo, row.key()))
		d.how(list, chosen, laneUsualKind(*row, cfg))
		return d, nil
	case "e":
		// Its own process, like enter: in the single mode it takes the stack, which may stop another lane.
		return start("emulator → "+row.Name, "emu", target)
	case "g":
		if !row.Managed {
			return say(row.Name + " is not a lane yet: press a to adopt it")
		}
		return start("agent for "+row.Name, "agent", target)
	case "o":
		lane := row.Lane
		d.busy = "browser → " + row.Name
		return d, func() tea.Msg {
			message, err := openWeb(lane, nil)
			if err != nil {
				return doneMsg(err.Error())
			}
			return doneMsg(message)
		}
	case "i":
		if !row.Managed {
			return say(row.Name + " is not a lane yet: press a to adopt it")
		}
		return start("installing "+row.Name, "setup", target)
	case "h":
		if !row.Managed {
			return say(row.Name + " is not a lane yet: press a to adopt it")
		}
		d.busy = "phone → " + row.Name + " (starting what it runs)"
		return d, phoneFor(row.Name, target)
	case "u":
		return start("starting dev servers of "+row.Name, "up", target)
	case "d":
		return start("stopping dev servers of "+row.Name, "down", target)
	case "c":
		return start("checking "+row.Name, "check", target)
	case "a":
		if row.Managed {
			return say(row.Name + " is a lane already")
		}
		return start("adopting "+row.Name, "adopt", row.Path)
	case "p":
		return start("opening proof", "proof", "open", target)
	case "l":
		return start("opening the ticket of "+row.Name, "open", "--ticket", target)
	case "L":
		pr := lanePR(*row)
		if pr == nil {
			return say(row.Name + " has no pull request yet")
		}
		return start(fmt.Sprintf("opening PR #%d", pr.Number), "open", "--pr", fmt.Sprint(pr.Number), "--repo", row.Repo)
	case "x":
		if row.IsMain {
			return say("the main checkout is not removed")
		}
		d.mode, d.input = "remove", ""
	}
	return d, nil
}

func (d dash) typed(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := d.visible()
	repo := d.repoAtCursor()

	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		d.mode = ""
		return d, nil

	case tea.KeyTab:
		if d.mode == "how" {
			d.nextKind()
		}
		return d, nil

	case tea.KeyUp, tea.KeyDown:
		if d.mode == "how" {
			step := 1
			if msg.Type == tea.KeyUp {
				step = -1
			}
			d.choice = min(len(d.openings)-1, max(0, d.choice+step))
		}
		return d, nil

	case tea.KeyEnter:
		mode, input := d.mode, strings.TrimSpace(d.input)
		d.mode = ""
		if mode == "remove" || mode == "force" || (input == "" && mode != "how") {
			d.held = ""
			return d, nil
		}
		switch mode {
		case "new":
			// What the lane is, is typed: how it opens is asked next.
			d.mode, d.pending, d.title = "how", input, "new lane "
			list, chosen := newOpenings(input, repo, blockingLease(repo, ""))
			d.how(list, chosen, repoUsualKind(repo))
			return d, nil
		case "how":
			return d.open()
		}
		return d.create(input)

	case tea.KeyBackspace:
		if r := []rune(d.input); len(r) > 0 && d.mode != "how" {
			d.input = string(r[:len(r)-1])
		}
		return d, nil

	case tea.KeyRunes, tea.KeySpace:
		if d.mode == "remove" && d.cursor < len(rows) {
			row := rows[d.cursor]
			d.mode = ""
			if msg.String() == "y" {
				d.busy, d.held = "removing "+row.Name, row.Repo+"/"+row.Name
				return d, self("rm", d.held)
			}
			return d, nil
		}
		if d.mode == "force" {
			target := d.held
			d.mode, d.held = "", ""
			if msg.String() == "D" {
				d.busy = "deleting " + target
				return d, self("rm", target, "--force")
			}
			return d, nil
		}
		if d.mode == "how" {
			switch key := msg.String(); key {
			case "k":
				d.choice = max(0, d.choice-1)
			case "j":
				d.choice = min(len(d.openings)-1, d.choice+1)
			default:
				// A digit names an opening and takes it.
				if at := int(key[0] - '1'); len(key) == 1 && at >= 0 && at < len(d.openings) {
					d.choice = at
					return d.open()
				}
			}
			return d, nil
		}
		d.input += msg.String()
	}
	return d, nil
}

// opening is one way a lane opens: what the dialog says of it, the kitt call
// behind it, and whether a prompt for the agent is typed first.
type opening struct {
	label string
	hint  string
	args  []string
	ask   bool
}

// newArgs is the `kitt new` call for what was typed, and whether it names an
// issue. "412 web admin" is an issue, then the apps the lane is about.
func newArgs(input, repo string) ([]string, bool) {
	words := strings.Fields(input)
	issue := len(words) > 0 && isNumber(words[0])
	if issue && len(words) > 1 {
		return []string{"new", words[0], "--repo", repo, "--apps", strings.Join(words[1:], ",")}, true
	}
	return []string{"new", input, "--repo", repo}, issue
}

// issueHint says what an agent put on an issue is told to reach.
const issueHint = "it reads the issue, builds it, proves it in the app and opens the PR; the dev servers start"

// newOpenings are the ways a lane that is yet to be made opens, and the one
// the dialog starts on: an issue is its own prompt, a name is a session.
// `held` is another lane's hard lease on the repo's stack, if any.
func newOpenings(input, repo string, held *Lease) ([]opening, int) {
	return newOpeningsFor(input, repo, held, false)
}

// newOpeningsFor is newOpenings where asIssue says the input is a tracker's ticket, which is an issue too.
func newOpeningsFor(input, repo string, held *Lease, asIssue bool) ([]opening, int) {
	args, issue := newArgs(input, repo)
	issue = issue || asIssue
	with := func(more ...string) []string { return append(append([]string{}, args...), more...) }
	list := []opening{
		{"a blank Claude", "the lane and an agent to talk to, no dev servers started", with("--blank", "--focus"), false},
		{"a blank Claude and the dev servers", "the same, with the lane's apps started on its ports", with("--blank", "--up", "--focus"), false},
	}
	chosen := 1
	if issue {
		list, chosen = append(list, opening{"Claude on the issue, through to a pull request", issueHint, with("--up"), false}), 2
	} else {
		list = append(list, opening{"Claude with a prompt and the dev servers", "you type what Claude is to do next, then it starts by itself", with("--up"), true})
	}
	if held != nil {
		list = append(list, takeover(held, with("--blank", "--up", "--focus", "--force")))
	}
	return list, chosen
}

// takeover is the opening that breaks another lane's hard lease with --force.
// It is only ever offered, last and never chosen by itself, and it says whose
// test it ends: without it the dev servers above fail against that lease.
func takeover(held *Lease, args []string) opening {
	return opening{
		"take over the stack (ends " + held.Name + "'s " + held.Reason + ")",
		held.Name + " holds it since " + ago(held.Since) + ": its servers stop and what it is testing fails; the dev servers start here",
		args, false,
	}
}

// blockingLease is the hard lease another lane holds on a repo's stack in the
// single mode, which only --force gets past; nil when nothing keeps `lane` out.
func blockingLease(repo, lane string) *Lease {
	if repo == "" {
		return nil
	}
	ref, err := findRepo(repo)
	if err != nil {
		return nil
	}
	cfg := loadRepoConfig(ref.Path, "")
	held, ok := readLease(repo)
	if !cfg.Stack.single() || !ok || held.Lane == lane || !held.blocks(cfg.Stack.ttl()) {
		return nil
	}
	return &held
}

// laneOpenings are the ways a lane that exists opens, by what is in it
// already: a workspace to go to, an agent at work, dev servers of its own.
// The dialog starts on the least of them that takes the person there. `held`
// is another lane's hard lease on the repo's stack, if any.
func laneOpenings(row LaneView, cfg RepoConfig, held *Lease) ([]opening, int) {
	focus := func(more ...string) []string {
		return append([]string{"focus", row.Repo + "/" + row.Name}, more...)
	}
	agent := row.AgentPane != ""
	issue := row.State != nil && row.State.Issue > 0
	// What runs for every lane (a database) is not this lane's to restart.
	var running []string
	for _, name := range row.Up {
		if app := cfg.app(name); app != nil && !app.Shared {
			running = append(running, name)
		}
	}

	var list []opening
	chosen := 0
	if row.Workspace != "" {
		list = append(list, opening{"go to it", "its workspace as it is: nothing is started", focus("--no-up"), false})
	}
	if !agent && len(running) == 0 {
		if row.Workspace == "" {
			chosen = len(list)
		}
		list = append(list, opening{"a blank Claude and the dev servers", "an agent to talk to, its apps started on its ports, its app in the emulator", focus("--blank"), false})
	}

	if agent {
		list = append(list, opening{"a new Claude", "one more agent, in a tab of its own: the one at work stays", focus("--new-agent", "--no-up"), false})
	} else {
		list = append(list, opening{"a blank Claude", "an agent to talk to, no dev servers started", focus("--blank", "--no-up"), false})
	}
	if len(running) > 0 {
		list = append(list, opening{"restart the dev servers", "stopped and started again: " + strings.Join(running, ", "), focus("--restart"), false})
	} else {
		list = append(list, opening{"the dev servers", "its apps started on its ports, its app in the emulator", focus(), false})
	}

	switch {
	case agent:
		list = append(list, opening{"tell Claude something", "you type it next: it goes to the agent at work", focus("--no-up"), true})
	case issue && row.State.Prompt != "":
		// The prompt the lane was made with goes before the issue's (agentPrompt): the label says so.
		list = append(list, opening{"Claude on the prompt the lane was made with", "it is given again, not kitt's issue prompt; the dev servers start", focus("--agent"), false})
	case issue:
		list = append(list, opening{"Claude on the issue, through to a pull request", issueHint, focus("--agent"), false})
	default:
		list = append(list, opening{"Claude with a prompt and the dev servers", "you type what Claude is to do next, then it starts by itself", focus(), true})
	}
	if held != nil {
		list = append(list, takeover(held, focus("--force")))
	}
	return list, chosen
}

// open acts on the choice made in the dialog: where the agent is to be told
// something, that is asked for first.
func (d dash) open() (tea.Model, tea.Cmd) {
	if d.choice < len(d.openings) && d.openings[d.choice].ask {
		d.mode, d.input = "prompt", ""
		return d, nil
	}
	return d.create("")
}

// create opens the pending lane the way it was chosen, as its own process: an
// install it has to run first must not write over this screen.
func (d dash) create(prompt string) (tea.Model, tea.Cmd) {
	d.mode = ""
	if d.choice >= len(d.openings) {
		return d, nil
	}
	// Back to the lanes: the one this opens or makes shows there.
	d.backlog.open = false
	args := append([]string{}, d.openings[d.choice].args...)
	if prompt != "" {
		args = append(args, "--prompt", prompt)
	}
	d.busy = d.title + d.pending
	return d, self(args...)
}

// laneTitle is what a lane row says the lane is for: its issue or ticket and
// title, else its pull request's title, else its branch.
func laneTitle(row LaneView) string {
	title := row.Branch
	switch {
	case row.State != nil && row.State.Title != "" && row.State.Issue > 0:
		title = fmt.Sprintf("#%d %s", row.State.Issue, row.State.Title)
	case row.State != nil && row.State.Title != "":
		title = row.State.Title
	case row.PR != nil:
		title = row.PR.Title
	}
	// A Linear lane has no title of its own: its ticket goes where an issue's number does.
	if row.State != nil && row.State.Ticket != "" && row.State.Issue == 0 {
		title = row.State.Ticket + " " + title
	} else if ownTicket(row.State) == nil && row.Linked.known() {
		title = row.Linked.ID + " " + title
	}
	return title
}

// ticketWord is a ticket's status in its column, nothing where that has no room.
func ticketWord(ts ticketState, width int) string {
	if width == 0 {
		return ""
	}
	text := cut(strings.ToLower(ts.Name), width) + " "
	switch ts.Kind {
	case "progress":
		return yellow.Render(text)
	case "review":
		return accent.Render(text)
	case "done":
		return green.Render(text)
	}
	return dim.Render(text)
}

// linkedWord is a pull request's ticket status, last on its line.
func linkedWord(t *linkedTicket) string {
	if !t.known() || t.State.Name == "" {
		return ""
	}
	return " " + ticketWord(t.State, len([]rune(t.State.Name)))
}

func cut(s string, width int) string {
	r := []rune(s)
	if width <= 0 {
		return ""
	}
	if len(r) > width {
		return string(r[:max(0, width-1)]) + "…"
	}
	return s + strings.Repeat(" ", width-len(r))
}

func (d dash) View() string {
	if !d.loaded {
		return "\n  " + dim.Render("reading lanes…")
	}
	width := d.width
	if width <= 0 {
		width = 100
	}
	if d.backlog.open {
		screen := d.backlogView(width)
		if d.mode == "how" {
			return overlay(screen, d.dialog(width), width, d.height)
		}
		return screen
	}
	rows := d.visible()

	var b strings.Builder
	needs, emulator, hidden, held := 0, "", 0, ""
	for _, row := range d.rows {
		if row.Lease != nil && row.Lease.Kind == "hard" {
			held = row.Name + " (" + row.Lease.Reason + ")"
		}
		if !row.Managed {
			hidden++
		}
		if row.Agent == "blocked" || row.Agent == "done" {
			needs++
		}
		if row.InEmulator {
			emulator = row.Name
		}
	}
	// The header: the logo, and beside it what matters at a glance, one fact a line.
	mark := logo(width)
	lanes := len(d.rows) - hidden
	first := bold.Render(fmt.Sprintf("%d lanes", lanes))
	if lanes == 1 {
		first = bold.Render("1 lane")
	}
	if len(d.prs) > 0 {
		first += dim.Render(fmt.Sprintf(" · %d open PRs without one", len(d.prs)))
	}
	if mark != nil && !logoNamesItself(width) {
		first = accent.Render("kitt") + dim.Render(" · ") + first
	}
	second := dim.Render("nobody is waiting for you")
	if needs > 0 {
		second = red.Render(fmt.Sprintf("%d waiting for you", needs))
	}
	third := dim.Render("emulator free")
	if emulator != "" {
		third = dim.Render("emulator → ") + cyan.Render(emulator)
	}
	if held != "" {
		third += dim.Render(" · stack held by ") + yellow.Render(held)
	}
	if d.phoneApp {
		third += dim.Render(" · ") + phoneLine(d.device)
	}
	info := []string{first, second, third}

	b.WriteString("\n")
	if mark == nil {
		b.WriteString("  " + accent.Render("kitt") + "  " + strings.Join(info, dim.Render(" · ")) + "\n")
	}
	for i, line := range mark {
		// The facts sit against the logo's lower lines.
		if at := i - (len(mark) - len(info)); at >= 0 {
			line += "   " + info[at]
		}
		b.WriteString("  " + line + "\n")
	}
	b.WriteString("\n")

	const nameW, appsW, agentW, gitW, prW, proofW = 26, 14, 10, 10, 13, 12
	titleW := min(46, max(12, width-(4+nameW+appsW+agentW+gitW+prW+proofW+8+7)))
	// The ticket's status takes its room from the title, when there is enough.
	stateW := 0
	if titleW >= 34 {
		stateW = 12
		titleW -= stateW + 1
	}

	repo := ""
	for i, row := range rows {
		if row.Repo != repo {
			repo = row.Repo
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString("  " + dim.Render(repo) + "\n")
		}

		pointer := "  "
		name := cut(row.Name, nameW)
		if i == d.cursor {
			pointer = accent.Render("▸ ")
			name = bold.Render(name)
		}
		if !row.Managed {
			b.WriteString(pointer + dim.Render("· "+cut(row.Name, nameW)+" "+cut(row.Branch, titleW)+" not a lane") + "\n")
			continue
		}

		b.WriteString(pointer + agentDot(row.Agent) + " " + name + " " + dim.Render(cut(laneTitle(row), titleW)) + " " + ticketWord(d.tickets[row.key()], stateW) + cyan.Render(cut(strings.Join(row.Touched, "·"), appsW)) + " " +
			agentCell(row.Agent, agentW) + gitCell(row, gitW) + prCell(row, prW) + proofCell(row, proofW) + marks(row) + "\n")
	}
	if hidden > 0 && !d.showAll {
		b.WriteString("\n  " + dim.Render(fmt.Sprintf("+ %d other worktrees · t shows them", hidden)) + "\n")
	}

	// Open pull requests without a lane: fetched and checked out only when asked.
	if len(d.prs) > 0 {
		b.WriteString("\n  " + dim.Render("open pull requests · enter checks one out as a lane") + "\n")
		for i, pr := range d.prs {
			if pr.Head != nil {
				b.WriteString("  " + dim.Render("◦ ") + magenta.Render(pr.Head.ID) + " " + cut(pr.Head.Title, min(70, max(20, width-60))) + "\n")
			}
			pointer := "  "
			label := cut(fmt.Sprintf("#%d", pr.PR.Number), 6)
			if len(rows)+i == d.cursor {
				pointer = accent.Render("▸ ")
				label = bold.Render(label)
			}
			state := prCell(LaneView{PR: pr.PR}, prW)
			draft := ""
			if pr.PR.Draft {
				draft = dim.Render(" draft")
			}
			title := pr.PR.Title
			if pr.Linked.known() {
				title = pr.Linked.ID + " " + title
			}
			if pr.Depth > 0 {
				title = strings.Repeat("  ", pr.Depth-1) + "└ " + title
			}
			if open := pr.Kin.openBlockers(); len(open) > 0 {
				draft += yellow.Render(" blocked by " + open[0].ID)
			}
			if pr.Under != nil {
				draft += dim.Render(fmt.Sprintf(" on #%d", pr.Under.Number))
			}
			b.WriteString(pointer + dim.Render("◦ ") + label + cut(title, min(70, max(20, width-60))) + " " +
				dim.Render(cut(pr.PR.Branch, 34)) + " " + state + draft + linkedWord(pr.Linked) + "\n")
		}
	}

	b.WriteString("\n")
	// A window lies over the lanes, which stay to be seen behind it.
	window := ""
	switch {
	case d.mode == "how":
		window = d.dialog(width)
		b.WriteString("\n")
	case d.mode == "phone":
		window = d.phoneWindow(width, d.height)
		b.WriteString("\n")
	case d.mode == "new":
		b.WriteString("  " + accent.Render("new lane") + dim.Render(" · issue number (plus apps, like \"412 web\") or a name for a session without a ticket: ") + d.input + "▏\n")
	case d.mode == "prompt":
		b.WriteString("  " + accent.Render(d.title+d.pending) + dim.Render(" · what Claude is to do: ") + d.input + "▏\n")
	case d.mode == "remove" && d.cursor < len(rows):
		b.WriteString("  " + red.Render("remove "+rows[d.cursor].Name+"?") + dim.Render(" y removes the worktree · any other key keeps it") + "\n")
	case d.mode == "force":
		b.WriteString("  " + red.Render(d.reason) + dim.Render(" · ") + red.Render("D") + dim.Render(" deletes it and everything unsaved in it · any other key keeps it") + "\n")
	case d.busy != "":
		b.WriteString("  " + yellow.Render("… "+d.busy) + "\n")
	case d.note != "" && time.Since(d.noteAt) < 20*time.Second:
		b.WriteString("  " + cut(d.note, width-4) + "\n")
	default:
		b.WriteString("\n")
	}
	b.WriteString("\n" + legend(width))

	if window != "" {
		return overlay(b.String(), window, width, d.height)
	}
	return b.String()
}

// overlay lays a window over the middle of a screen. Each line of the screen
// keeps what is left and right of the window, colours included.
func overlay(screen, window string, width, height int) string {
	lines := strings.Split(screen, "\n")
	for len(lines) < height {
		lines = append(lines, "")
	}
	over := strings.Split(window, "\n")
	for len(lines) < len(over) {
		lines = append(lines, "")
	}
	wide := lipgloss.Width(window)
	left, top := max(0, (width-wide)/2), (len(lines)-len(over))/2

	const reset = "\x1b[0m"
	for i, line := range over {
		behind := lines[top+i]
		before := ansi.Truncate(behind, left, "")
		before += strings.Repeat(" ", left-lipgloss.Width(before))
		// A line of the window may be shorter than the window is wide.
		line += strings.Repeat(" ", wide-lipgloss.Width(line))
		lines[top+i] = before + reset + line + reset + ansi.TruncateLeft(behind, left+wide, "")
	}
	return strings.Join(lines, "\n")
}

// dialog asks how the pending lane opens.
func (d dash) dialog(width int) string {
	var b strings.Builder
	b.WriteString(accent.Render(d.title) + bold.Render(d.pending) + "\n\n")
	for i, opening := range d.openings {
		pointer, line := "  ", fmt.Sprintf("%d  %s", i+1, opening.label)
		if i == d.choice {
			pointer, line = accent.Render("▸ "), bold.Render(line)
		}
		b.WriteString(pointer + line + "\n     " + dim.Render(opening.hint) + "\n")
	}
	if line := d.kindLine(); line != "" {
		b.WriteString("\n" + line + "\n")
	}
	b.WriteString("\n" + dim.Render(fmt.Sprintf("↑↓ or 1-%d · enter takes it · esc leaves it", len(d.openings))))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("12")).
		Padding(1, 3).MaxWidth(max(20, width-2)).Render(b.String())
}

// phoneWindow shows how a phone loads the lane: the code to scan, and the
// address to type where the pane is too small for the code.
func (d dash) phoneWindow(width, height int) string {
	address := d.phone.link
	if at := strings.Index(address, "url="); at >= 0 {
		if plain, err := url.QueryUnescape(address[at+4:]); err == nil {
			address = plain
		}
	}
	var b strings.Builder
	b.WriteString(accent.Render("phone → ") + bold.Render(d.phone.lane) + "\n\n")
	code := qr(d.phone.link)
	// The frame, the lines around the code and the notes take their share of the pane.
	if lipgloss.Height(code)+10+len(d.phone.notes) <= height && lipgloss.Width(code)+8 <= width {
		b.WriteString(code + "\n\n" + dim.Render("scan it with the phone's camera, or type into the dev client:") + "\n")
	} else {
		b.WriteString(dim.Render("this pane is too small for the code (kitt phone prints it). In the dev client, type:") + "\n")
	}
	b.WriteString(bold.Render(address) + "\n")
	for _, note := range d.phone.notes {
		b.WriteString(yellow.Render("! "+note) + "\n")
	}
	b.WriteString("\n" + dim.Render("open it once in the dev client: every lane sent with h comes there · any key closes"))
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("12")).
		Padding(1, 3).MaxWidth(max(20, width-2)).Render(b.String())
}

// legend lists every key, wrapped to the pane: a narrow split must not cut one off.
func legend(width int) string {
	keys := [][2]string{
		{"enter", "open lane"}, {"e", "emulator"}, {"h", "to phone"}, {"o", "browser"}, {"g", "agent"}, {"i", "install"}, {"u", "up"}, {"d", "down"}, {"c", "check"},
		{"p", "proof"}, {"l", "ticket"}, {"L", "PR"}, {"n", "new"}, {"b", "backlog"}, {"a", "adopt"}, {"x", "remove"}, {"t", "all worktrees"}, {"w", "reopen in herdr"}, {"q", "quit"},
	}
	var b strings.Builder
	line := 2
	b.WriteString("  ")
	for i, key := range keys {
		item := len([]rune(key[0])) + 1 + len([]rune(key[1]))
		if i > 0 {
			if line+3+item > width-2 {
				b.WriteString("\n  ")
				line = 2
			} else {
				b.WriteString(dim.Render(" · "))
				line += 3
			}
		}
		b.WriteString(accent.Render(key[0]) + " " + dim.Render(key[1]))
		line += item
	}
	b.WriteString("\n  " + green.Render("▲") + dim.Render(" dev servers up · ") + cyan.Render("▣") + dim.Render(" in the emulator · ") + magenta.Render("◆") + dim.Render(" on the phone") + "\n")
	return b.String()
}

func agentDot(status string) string {
	switch status {
	case "blocked":
		return red.Render("●")
	case "done":
		return green.Render("●")
	case "working":
		return yellow.Render("●")
	case "idle":
		return dim.Render("○")
	}
	return dim.Render("·")
}

func agentCell(status string, width int) string {
	switch status {
	case "blocked":
		return red.Render(cut("needs you", width))
	case "done":
		return green.Render(cut("finished", width))
	case "working":
		return yellow.Render(cut("working", width))
	case "idle":
		return dim.Render(cut("idle", width))
	}
	return dim.Render(cut("–", width))
}

func gitCell(row LaneView, width int) string {
	var parts []string
	if row.Dirty > 0 {
		parts = append(parts, fmt.Sprintf("±%d", row.Dirty))
	}
	if row.Behind > 0 && !row.IsMain {
		parts = append(parts, fmt.Sprintf("↓%d", row.Behind))
	}
	text := cut(strings.Join(parts, " "), width)
	if row.Dirty > 0 {
		return cyan.Render(text)
	}
	return yellow.Render(text)
}

func prCell(row LaneView, width int) string {
	if row.PR == nil {
		return cut("", width)
	}
	text := cut(prText(row), width)
	switch {
	case row.PR.State == "MERGED":
		return magenta.Render(text)
	case row.PR.State == "CLOSED":
		return dim.Render(text)
	case row.PR.Checks == "fail":
		return red.Render(text)
	case row.PR.Checks == "running":
		return yellow.Render(text)
	}
	return green.Render(text)
}

func proofCell(row LaneView, width int) string {
	// A lane that cannot run yet says so before anything else.
	switch row.Install {
	case "installing":
		return yellow.Render(cut("installing…", width))
	case "missing":
		return red.Render(cut("no install·i", width))
	}
	text := proofText(row)
	if text == "-" {
		text = ""
		if row.State != nil && row.State.Checks != nil {
			text = "checks ✓"
			if len(row.State.Checks.Failed) > 0 {
				text = "checks ✗"
			}
			if row.State.Checks.Tree != row.Tree {
				text += "?"
			}
		}
		if strings.Contains(text, "✗") {
			return red.Render(cut(text, width))
		}
		return dim.Render(cut(text, width))
	}
	switch {
	case strings.Contains(text, "✗"):
		return red.Render(cut(text, width))
	case strings.Contains(text, "✓"):
		return green.Render(cut(text, width))
	}
	return yellow.Render(cut(text, width))
}

func marks(row LaneView) string {
	out := ""
	switch {
	case len(row.Up) > 0 && len(row.Down) == 0:
		out += green.Render("▲ ")
	case len(row.Up) > 0:
		out += yellow.Render("▲ ")
	default:
		out += "  "
	}
	if row.InEmulator {
		out += cyan.Render("▣")
	}
	if row.OnPhone {
		out += magenta.Render("◆")
	}
	if row.Lease != nil && row.Lease.Kind == "hard" {
		out += yellow.Render("⚿")
	}
	return out + hostedMark(row)
}

// phoneLine is the header's word on the phone: the lane it is sent, and whether it is there.
func phoneLine(device *DeviceState) string {
	switch {
	case device == nil:
		return dim.Render("phone: h sends a lane")
	case !relayRunning(device):
		return dim.Render("phone → ") + yellow.Render(device.Name) + dim.Render(" (relay down: h again)")
	case device.Open > 0 && device.fromHere():
		return dim.Render("phone → ") + magenta.Render(device.Name) + yellow.Render(fmt.Sprintf(" only this machine (emulator) connected: open %s:%d on the phone", device.Host, device.Port))
	case device.Open > 0:
		return dim.Render("phone → ") + magenta.Render(device.Name) + green.Render(" connected ("+device.Addr+")")
	default:
		return dim.Render("phone → ") + magenta.Render(device.Name) + yellow.Render(fmt.Sprintf(" not connected: open %s:%d", device.Host, device.Port))
	}
}
