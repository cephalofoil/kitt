package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// calls lists openings as the kitt calls behind them, a "?" after one that asks for a prompt first.
func calls(list []opening) []string {
	var out []string
	for _, opening := range list {
		call := strings.Join(opening.args, " ")
		if opening.ask {
			call += " ?"
		}
		out = append(out, call)
	}
	return out
}

func same(t *testing.T, what string, got []string, chosen int, want []string, wantChosen int) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") || chosen != wantChosen {
		t.Errorf("%s: starts on %d, want %d\n got  %s\n want %s", what, chosen, wantChosen, strings.Join(got, " | "), strings.Join(want, " | "))
	}
}

func TestNewOpenings(t *testing.T) {
	list, chosen := newOpenings("tryout", "r", nil)
	same(t, "a name", calls(list), chosen, []string{
		"new tryout --repo r --blank --focus",
		"new tryout --repo r --blank --up --focus",
		"new tryout --repo r --up ?",
	}, 1)

	list, chosen = newOpenings("412 web admin", "r", nil)
	same(t, "an issue and its apps", calls(list), chosen, []string{
		"new 412 --repo r --apps web,admin --blank --focus",
		"new 412 --repo r --apps web,admin --blank --up --focus",
		"new 412 --repo r --apps web,admin --up",
	}, 2)
}

func TestLaneOpenings(t *testing.T) {
	cfg := RepoConfig{Apps: []App{
		{Name: "mobile", Kind: "expo"},
		{Name: "api", Kind: "backend"},
		{Name: "supabase", Kind: "backend", Shared: true},
	}}
	row := func(change func(*LaneView)) LaneView {
		view := LaneView{Lane: Lane{Repo: "r", Name: "lane", Managed: true}}
		change(&view)
		return view
	}

	// Nothing of the lane is open or running: the dialog starts on all of it.
	list, chosen := laneOpenings(row(func(v *LaneView) { v.Up = []string{"supabase"} }), cfg, nil)
	same(t, "a lane that is closed", calls(list), chosen, []string{
		"focus r/lane --blank",
		"focus r/lane --blank --no-up",
		"focus r/lane",
		"focus r/lane ?",
	}, 0)

	// Open, an agent at work, servers of its own: go to it, or add to what is there.
	list, chosen = laneOpenings(row(func(v *LaneView) {
		v.Workspace, v.AgentPane, v.Up = "w1", "p1", []string{"mobile", "supabase", "api"}
		v.State = &LaneState{Issue: 412}
	}), cfg, nil)
	same(t, "a lane at work", calls(list), chosen, []string{
		"focus r/lane --no-up",
		"focus r/lane --new-agent --no-up",
		"focus r/lane --restart",
		"focus r/lane --no-up ?",
	}, 0)
	if hint := list[2].hint; !strings.Contains(hint, "mobile, api") || strings.Contains(hint, "supabase") {
		t.Errorf("restart names %q: the lane's own servers, not the shared one", hint)
	}

	// Open but idle, with an issue: the agent can start on it by itself.
	list, chosen = laneOpenings(row(func(v *LaneView) { v.Workspace, v.State = "w1", &LaneState{Issue: 412} }), cfg, nil)
	same(t, "an open issue lane with nothing running", calls(list), chosen, []string{
		"focus r/lane --no-up",
		"focus r/lane --blank",
		"focus r/lane --blank --no-up",
		"focus r/lane",
		"focus r/lane --agent",
	}, 0)
	if label := list[4].label; !strings.Contains(label, "on the issue") {
		t.Errorf("an issue lane without a prompt of its own offers %q", label)
	}

	// Made with a prompt, the lane's agent is given that prompt again, not the issue: the dialog says so.
	stored := row(func(v *LaneView) { v.Workspace, v.State = "w1", &LaneState{Issue: 412, Prompt: "Fix the login"} })
	list, _ = laneOpenings(stored, cfg, nil)
	if last := list[len(list)-1]; strings.Contains(last.label, "issue") || !strings.Contains(last.label, "prompt") {
		t.Errorf("an issue lane with a stored prompt offers %q", last.label)
	}
	if got := agentPrompt(stored.Lane, cfg, ""); got != "Fix the login" {
		t.Errorf("the agent of that lane is told %q", got)
	}
}

func TestOverlay(t *testing.T) {
	screen := strings.Repeat(red.Render("abcdefghijklmnopqrst")+"\n", 6) + "short"
	got := strings.Split(overlay(screen, "╭────╮\n│ hi │\n╰────╯", 20, 7), "\n")
	if len(got) != 7 {
		t.Fatalf("the screen has %d lines after the window, 7 before", len(got))
	}
	// Seven lines, a window of three: lines 2 to 4, columns 7 to 12.
	for i, line := range got {
		plain := ansi.Strip(line)
		switch {
		case i == 3 && plain != "abcdefg│ hi │nopqrst":
			t.Errorf("line %d = %q: the screen is not kept beside the window", i, plain)
		case (i < 2 || i == 5) && plain != "abcdefghijklmnopqrst":
			t.Errorf("line %d = %q: a line the window does not reach has changed", i, plain)
		}
	}
	// A screen shorter than the window, as before the lanes are read, still takes it.
	if out := overlay("", "│ hi │", 20, 0); !strings.Contains(out, "│ hi │") {
		t.Errorf("an empty screen lost the window: %q", out)
	}
}

// keys feeds the dashboard what a person types.
func keys(d dash, typed string, then ...tea.KeyType) dash {
	for _, r := range typed {
		model, _ := d.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		d = model.(dash)
	}
	for _, key := range then {
		model, _ := d.Update(tea.KeyMsg{Type: key})
		d = model.(dash)
	}
	return d
}

func TestNewLaneDialog(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())

	// A name: the dialog opens on a blank Claude with the dev servers.
	d := keys(dash{mode: "new"}, "tryout", tea.KeyEnter)
	if d.mode != "how" || d.pending != "tryout" || d.choice != 1 || len(d.openings) != 3 {
		t.Fatalf("after a name: mode %q, pending %q, choice %d of %d", d.mode, d.pending, d.choice, len(d.openings))
	}
	if view := d.dialog(80); !strings.Contains(view, "new lane tryout") || !strings.Contains(view, "a blank Claude and the dev servers") {
		t.Errorf("the dialog does not show the lane and its openings:\n%s", view)
	}
	// Up and down stay inside the openings, and a digit past them does nothing.
	if d = keys(d, "", tea.KeyUp, tea.KeyUp, tea.KeyUp); d.choice != 0 {
		t.Errorf("choice after three ups = %d, want 0", d.choice)
	}
	if d = keys(d, "7"); d.mode != "how" || d.choice != 0 {
		t.Errorf("after a digit with no opening: mode %q, choice %d", d.mode, d.choice)
	}
	// A name told to start by itself has no prompt yet: it is asked for, and up no longer changes the choice.
	if d = keys(d, "3"); d.mode != "prompt" || d.choice != 2 {
		t.Fatalf("after 3 on a name: mode %q, choice %d", d.mode, d.choice)
	}
	if d = keys(d, "go", tea.KeyUp); d.choice != 2 || d.input != "go" {
		t.Errorf("while typing the prompt: choice %d, input %q", d.choice, d.input)
	}

	// An issue: the dialog opens on the agent starting by itself, and esc leaves it.
	d = keys(dash{mode: "new"}, "412 web", tea.KeyEnter)
	if d.mode != "how" || d.choice != 2 {
		t.Fatalf("after an issue: mode %q, choice %d", d.mode, d.choice)
	}
	if d = keys(d, "", tea.KeyEsc); d.mode != "" {
		t.Errorf("mode after esc = %q", d.mode)
	}
}

func TestEnterOnALane(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	row := LaneView{Lane: Lane{Repo: "r", Name: "lane", Managed: true}, Workspace: "w1", AgentPane: "p1"}
	d := keys(dash{rows: []LaneView{row}}, "", tea.KeyEnter)
	if d.mode != "how" || d.title != "open " || d.choice != 0 {
		t.Fatalf("after enter: mode %q, title %q, choice %d", d.mode, d.title, d.choice)
	}
	view := d.dialog(90)
	for _, want := range []string{"open lane", "go to it", "a new Claude", "tell Claude something"} {
		if !strings.Contains(view, want) {
			t.Errorf("the dialog of an open lane with an agent lacks %q:\n%s", want, view)
		}
	}
	// Telling the agent something asks what.
	if d = keys(d, "", tea.KeyDown, tea.KeyDown, tea.KeyDown, tea.KeyEnter); d.mode != "prompt" {
		t.Errorf("after choosing to tell Claude something: mode %q", d.mode)
	}
}

func TestBacklog(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	issues := []Issue{
		{Number: 412, Title: "Empty state for the library", Labels: []string{"mobile", "ux"}, Author: "ada",
			Body: "<!-- template -->\n## What\n\nShow something when there are no recipes.\n\n\n```\ncode here\n```\n" + strings.Repeat("One more line of it.\n\n", 40)},
		{Number: 409, Title: "Login fails on a slow network", Labels: []string{"bug"}, Author: "bob"},
	}
	lane := LaneView{Lane: Lane{Repo: "r", Name: "409-login", Managed: true, State: &LaneState{Issue: 409}}, Workspace: "w1"}
	d := dash{loaded: true, width: 140, height: 30, rows: []LaneView{lane},
		backlog: backlog{open: true, repo: "r", issues: issues, loaded: true}}

	view := ansi.Strip(d.View())
	for _, want := range []string{"backlog · r · 2 open issues", "#412", "Show something when there are no recipes.", "by ada", "mobile · ux", "◆ lane", "space reads on"} {
		if !strings.Contains(view, want) {
			t.Errorf("the backlog lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "template") || strings.Contains(view, "```") {
		t.Errorf("the backlog shows what is not the issue's text:\n%s", view)
	}
	if lines := strings.Count(view, "\n"); lines > 30 {
		t.Errorf("the backlog is %d lines in a pane of 30", lines)
	}
	// A narrow pane has the list above the issue, and stays inside it too.
	narrow := d
	narrow.width = 70
	for _, line := range strings.Split(ansi.Strip(narrow.View()), "\n") {
		if len([]rune(line)) > 70 {
			t.Errorf("a line of the narrow backlog is %d wide: %q", len([]rune(line)), line)
		}
	}

	// Reading on scrolls the issue, moving to another starts it at the top.
	if d = keys(d, " "); d.backlog.scroll == 0 {
		t.Error("space did not read on")
	}
	if d = keys(d, "j"); d.backlog.cursor != 1 || d.backlog.scroll != 0 {
		t.Errorf("after j: cursor %d, scroll %d", d.backlog.cursor, d.backlog.scroll)
	}

	// An issue that has a lane is gone into.
	in := keys(d, "", tea.KeyEnter)
	if in.mode != "how" || in.title != "open " || in.pending != "409-login" {
		t.Errorf("enter on an issue with a lane: mode %q, title %q, pending %q", in.mode, in.title, in.pending)
	}

	// A filter takes letters that are keys elsewhere; one without a lane gets its lane made.
	d = keys(d, "/", tea.KeyRunes)
	d = keys(d, "bq ux", tea.KeyBackspace, tea.KeyBackspace, tea.KeyBackspace, tea.KeyBackspace, tea.KeyBackspace)
	if !d.backlog.open || !d.backlog.typing || d.backlog.filter != "" {
		t.Fatalf("while typing a filter: open %v, typing %v, filter %q", d.backlog.open, d.backlog.typing, d.backlog.filter)
	}
	d = keys(d, "ux", tea.KeyEnter)
	if shown := d.shownIssues(); len(shown) != 1 || shown[0].Number != 412 || d.backlog.cursor != 0 {
		t.Fatalf("filter ux shows %v, cursor %d", shown, d.backlog.cursor)
	}
	d = keys(d, "", tea.KeyEnter)
	same(t, "an issue of the backlog", calls(d.openings), d.choice, []string{
		"new 412 --repo r --blank --focus",
		"new 412 --repo r --blank --up --focus",
		"new 412 --repo r --up",
	}, 2)
	if view := ansi.Strip(d.View()); !strings.Contains(view, "new lane #412 Empty state") || !strings.Contains(view, "through to a pull request") || !strings.Contains(view, "backlog · r") {
		t.Errorf("the dialog over the backlog:\n%s", view)
	}
	// Taking one leaves the backlog: the lane shows among the lanes.
	if d = keys(d, "1"); d.backlog.open || d.busy == "" {
		t.Errorf("after taking an opening: backlog open %v, busy %q", d.backlog.open, d.busy)
	}

	// Esc clears a filter first, then leaves.
	d = dash{loaded: true, backlog: backlog{open: true, repo: "r", issues: issues, loaded: true, filter: "bug"}}
	if d = keys(d, "", tea.KeyEsc); !d.backlog.open || d.backlog.filter != "" {
		t.Errorf("first esc: open %v, filter %q", d.backlog.open, d.backlog.filter)
	}
	if d = keys(d, "", tea.KeyEsc); d.backlog.open {
		t.Error("second esc did not leave the backlog")
	}
}

// A Linear lane shows its ticket where an issue lane shows its number, in the same width.
func TestLaneRowShowsTicket(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	ticket := LaneView{Lane: Lane{Repo: "r", Name: "eng-123-fix-login", Branch: "user/eng-123-fix-login", Managed: true,
		State: &LaneState{Ticket: "ENG-123", Branch: "user/eng-123-fix-login"}}}
	issue := LaneView{Lane: Lane{Repo: "r", Name: "412-empty", Branch: "feat/412-empty", Managed: true,
		State: &LaneState{Issue: 412, Title: "Empty state"}}}
	if got := laneTitle(ticket); got != "ENG-123 user/eng-123-fix-login" {
		t.Errorf("ticket lane title %q", got)
	}
	if got := laneTitle(issue); got != "#412 Empty state" {
		t.Errorf("issue lane title %q", got)
	}

	d := dash{loaded: true, width: 140, height: 30, rows: []LaneView{ticket, issue}}
	view := ansi.Strip(d.View())
	var widths []int
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "eng-123-fix-login ") || strings.Contains(line, "412-empty ") {
			widths = append(widths, len([]rune(strings.TrimRight(line, " "))))
		}
	}
	if !strings.Contains(view, "ENG-123 user/") || !strings.Contains(view, "#412 Empty state") || len(widths) != 2 {
		t.Fatalf("the lane rows:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if len([]rune(line)) > 140 {
			t.Errorf("a line is %d wide in a pane of 140: %q", len([]rune(line)), line)
		}
	}
}

func TestIssuePrompt(t *testing.T) {
	lane := Lane{State: &LaneState{Issue: 412, Title: "Empty state"}}
	prompt := agentPrompt(lane, RepoConfig{}, "")
	for _, want := range []string{"#412: Empty state", "gh issue view 412", "kitt check", "kitt card post", "gh pr create", "Closes #412", "Do not merge"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the issue prompt lacks %q", want)
		}
	}
}

// [ship] draft reaches the agent's prompt, for a GitHub issue and a tracker's ticket.
func TestPromptOpensADraft(t *testing.T) {
	prompts := func(cfg RepoConfig) []string {
		return []string{agentPrompt(Lane{State: &LaneState{Issue: 412, Title: "Empty state"}}, cfg, ""),
			ticketPrompt(cfg, Issue{Ticket: "ENG-12", Title: "Empty state"})}
	}
	for _, prompt := range prompts(RepoConfig{Ship: ShipCfg{Draft: true}}) {
		if !strings.Contains(prompt, "`gh pr create --draft`") || !strings.Contains(prompt, "a person marks it ready") {
			t.Errorf("no draft: %s", prompt)
		}
	}
	for _, prompt := range prompts(RepoConfig{}) {
		if strings.Contains(prompt, "draft") || strings.Contains(prompt, "%!") {
			t.Errorf("a draft nobody asked for: %s", prompt)
		}
	}
}

// Another lane's hard lease: the dialog offers to take the stack over, last,
// never as the choice it starts on, naming whose test that ends.
func TestTakeoverOpening(t *testing.T) {
	held := &Lease{Name: "other", Kind: "hard", Reason: "claim: maestro login", Since: time.Now().Add(-3 * time.Minute)}
	cfg := RepoConfig{Apps: []App{{Name: "api", Kind: "backend"}}}
	row := LaneView{Lane: Lane{Repo: "r", Name: "lane", Managed: true}, Workspace: "w1"}

	plain, plainChosen := laneOpenings(row, cfg, nil)
	list, chosen := laneOpenings(row, cfg, held)
	same(t, "a lane another lane's test keeps out", calls(list), chosen, append(calls(plain), "focus r/lane --force"), plainChosen)
	if label := list[len(list)-1].label; label != "take over the stack (ends other's claim: maestro login)" {
		t.Errorf("the takeover says %q", label)
	}
	for _, opening := range plain {
		if strings.Contains(strings.Join(opening.args, " "), "--force") {
			t.Errorf("an opening forces without a held lease: %v", opening.args)
		}
	}

	list, chosen = newOpenings("tryout", "r", held)
	same(t, "a new lane while another lane's test runs", calls(list), chosen, []string{
		"new tryout --repo r --blank --focus",
		"new tryout --repo r --blank --up --focus",
		"new tryout --repo r --up ?",
		"new tryout --repo r --blank --up --focus --force",
	}, 1)
}

// Only a live hard lease of another lane in the single mode asks for a takeover.
func TestBlockingLease(t *testing.T) {
	w := newStackWorld(t, "single")
	repo := t.TempDir()
	write := func(toml string) {
		if err := os.WriteFile(filepath.Join(repo, "kitt.toml"), []byte("name = \"r\"\nbase = \"main\"\n"+toml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("[stack]\nmode = \"single\"\n")
	if err := saveGlobal(Global{Repos: []RepoRef{{Name: "r", Path: repo}}}); err != nil {
		t.Fatal(err)
	}
	a, b := w.lane("a").key(), w.lane("b").key()

	if blockingLease("r", b) != nil {
		t.Fatal("a free stack blocks")
	}
	_, _ = w.acquire("a", "soft", 0, false)
	if blockingLease("r", b) != nil {
		t.Fatal("a soft lease blocks")
	}
	_, _ = w.acquire("a", "hard", 0, false)
	if held := blockingLease("r", b); held == nil || held.Name != "a" {
		t.Fatalf("a's hard lease, seen from b: %+v", held)
	}
	if blockingLease("r", a) != nil || blockingLease("r", "") == nil {
		t.Fatal("the holder is kept out of its own lease, or a new lane is not")
	}

	// Enter on b: the dialog offers the takeover.
	row := LaneView{Lane: w.lane("b")}
	d := keys(dash{rows: []LaneView{row}}, "", tea.KeyEnter)
	if view := d.dialog(120); !strings.Contains(view, "take over the stack (ends a's hard-test)") {
		t.Errorf("the dialog lacks the takeover:\n%s", view)
	}

	w.dead[w.lease().Holder] = true
	if blockingLease("r", b) != nil {
		t.Fatal("a stale lease blocks")
	}
	w.dead = map[int]bool{}
	write("")
	if blockingLease("r", b) != nil {
		t.Fatal("the parallel mode blocks")
	}
}

// A Linear ticket has no number: the list names it by its id, whole, as the
// preview beside it does.
func TestBacklogListNamesATicketByItsID(t *testing.T) {
	issues := []Issue{{Ticket: "SLM-128", Title: "First"}, {Ticket: "LONGKEY-1234", Title: "Second"}, {Number: 412, Title: "Third"}}
	d := dash{loaded: true, width: 140, height: 30, backlog: backlog{open: true, repo: "r", issues: issues, loaded: true}}
	var rows []string
	for _, line := range strings.Split(ansi.Strip(d.backlogView(140)), "\n") {
		if list, _, beside := strings.Cut(line, "│"); beside {
			rows = append(rows, list)
		}
	}
	if len(rows) < len(issues) {
		t.Fatalf("%d rows: %q", len(rows), rows)
	}
	at := strings.Index(rows[1], "Second")
	for i, want := range []string{"SLM-128 ", "LONGKEY-1234 ", "#412 "} {
		if !strings.Contains(rows[i], want) || strings.Contains(rows[i], "#0") {
			t.Errorf("row %d lacks %q: %q", i, want, rows[i])
		}
		if title := issues[i].Title; len([]rune(rows[i][:max(0, strings.Index(rows[i], title))])) != len([]rune(rows[1][:max(0, at)])) {
			t.Errorf("the titles are not in one column: %q", rows)
		}
	}
}

// Linear's backlog lists one state: a ticket in another is found by its whole key.
func TestBacklogFindsATicketTheListLacks(t *testing.T) {
	t.Setenv("KITT_HOME", t.TempDir())
	listed := []Issue{{Ticket: "ENG-128", Title: "Listed", State: "Todo"}}
	d := dash{loaded: true, width: 140, height: 30, backlog: backlog{open: true, repo: "r", loaded: true, issues: listed, state: "Todo", team: "ENG"}}
	if view := ansi.Strip(d.View()); !strings.Contains(view, "1 issue in Todo") {
		t.Errorf("the backlog does not say which issues it lists:\n%s", view)
	}

	d = keys(d, "/eng-128")
	if d.backlog.lookSoon() != nil {
		t.Error("a listed ticket is looked up")
	}
	d = keys(d, "", tea.KeyBackspace)
	d = keys(d, "9")
	if d.backlog.lookSoon() == nil {
		t.Fatal("ENG-129 is not looked up")
	}
	// The wait for ENG-12 ends after the filter has moved on.
	if _, cmd := d.Update(lookMsg{repo: "r", ticket: "ENG-12"}); cmd != nil {
		t.Error("a ticket typed past is looked up")
	}
	model, cmd := d.Update(lookMsg{repo: "r", ticket: "ENG-129"})
	if cmd == nil {
		t.Fatal("no lookup")
	}
	model, _ = model.Update(foundMsg{repo: "r", ticket: "ENG-129", issue: Issue{Ticket: "ENG-129", Title: "Close cooking mode", State: "Backlog"}})
	d = model.(dash)
	if shown := d.shownIssues(); len(shown) != 1 || shown[0].Ticket != "ENG-129" {
		t.Fatalf("shown %+v", shown)
	}
	if view := ansi.Strip(d.View()); !strings.Contains(view, "Close cooking mode") || !strings.Contains(view, "Backlog") {
		t.Errorf("the issue found lacks its title or state:\n%s", view)
	}
	// It belongs to its filter only.
	if shown := keys(d, "", tea.KeyBackspace).shownIssues(); len(shown) != 1 || shown[0].Ticket != "ENG-128" {
		t.Errorf("after the filter moved on: %+v", shown)
	}

	model, _ = keys(d, "0").Update(lookMsg{repo: "r", ticket: "ENG-1290"})
	model, _ = model.Update(foundMsg{repo: "r", ticket: "ENG-1290", failed: "Linear has no issue ENG-1290"})
	if view := ansi.Strip(model.(dash).View()); !strings.Contains(view, "Linear has no issue ENG-1290") {
		t.Errorf("a ticket that is not there is not named:\n%s", view)
	}
}
