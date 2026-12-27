package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// opened records what would have opened: the app's links and the pages. hasApp
// says whether the machine has Linear's desktop app.
type opened struct{ apps, pages []string }

func useOpener(t *testing.T, hasApp bool) *opened {
	t.Helper()
	o := &opened{}
	oldPage, oldApp := openPage, openApp
	openPage = func(page string) error { o.pages = append(o.pages, page); return nil }
	openApp = func(link string) bool {
		if hasApp {
			o.apps = append(o.apps, link)
		}
		return hasApp
	}
	t.Cleanup(func() { openPage, openApp = oldPage, oldApp })
	return o
}

// askedTracker counts what a lookup asks the tracker.
type askedTracker struct {
	fakeTracker
	asked []string
}

func (a *askedTracker) issue(id string) (Issue, error) {
	a.asked = append(a.asked, id)
	return a.fakeTracker.issue(id)
}

func useAskedTracker(t *testing.T, issues ...Issue) *askedTracker {
	t.Helper()
	a := &askedTracker{fakeTracker: fakeTracker{issues: map[string]Issue{}}}
	for _, it := range issues {
		a.issues[it.arg()] = it
	}
	old := trackerFor
	trackerFor = func(RepoConfig, string) (tracker, error) { return a, nil }
	t.Cleanup(func() { trackerFor = old })
	return a
}

func TestLinearAppURL(t *testing.T) {
	for page, want := range map[string]string{
		"https://linear.app/acme/issue/ENG-12/a-login":             "linear://acme/issue/ENG-12/a-login",
		"https://linear.app/acme/issue/ENG-12/a%20b?x=1#comment-9": "linear://acme/issue/ENG-12/a%20b?x=1#comment-9",
		"https://linear.review/Acme/App/pull/21":                   "linear://review/Acme/App/pull/21",
		"https://github.com/acme/app/pull/21":                      "",
		"https://linear.app.evil.example/acme/issue/ENG-12":        "",
		"https://me:pw@linear.app/acme/issue/ENG-12":               "",
		"http://linear.app/acme/issue/ENG-12":                      "",
		"https://linear.app/":                                      "",
		"not a url\x7f":                                            "",
	} {
		if got := linearAppURL(page); got != want {
			t.Errorf("linearAppURL(%q) = %q, want %q", page, got, want)
		}
	}
}

func TestOpenLinkPrefersTheApp(t *testing.T) {
	page := "https://linear.app/acme/issue/ENG-12"
	o := useOpener(t, true)
	if err := openLink(page); err != nil || len(o.apps) != 1 || len(o.pages) != 0 {
		t.Errorf("with the app: %+v %v", o, err)
	}
	if err := openLink("https://github.com/acme/app/issues/1"); err != nil || len(o.apps) != 1 || len(o.pages) != 1 {
		t.Errorf("a GitHub page is the browser's: %+v %v", o, err)
	}
	o = useOpener(t, false)
	if err := openLink(page); err != nil || len(o.pages) != 1 || o.pages[0] != page {
		t.Errorf("without the app, the same page: %+v %v", o, err)
	}
}

func TestTicketOf(t *testing.T) {
	linearURL := "https://linear.app/acme/issue/ENG-12/login"
	for name, tc := range map[string]struct {
		st           *LaneState
		branch, team string
		want         *laneTicket
	}{
		"its own ticket":            {&LaneState{Ticket: "ENG-12", URL: linearURL}, "tom/eng-99-x", "ENG", &laneTicket{"ENG-12", "linear", linearURL}},
		"a ticket, a PR's address":  {&LaneState{Ticket: "ENG-12", URL: "https://github.com/a/b/pull/3"}, "x", "ENG", &laneTicket{"ENG-12", "linear", ""}},
		"a GitHub issue":            {&LaneState{Issue: 412, URL: "https://github.com/a/b/issues/412"}, "x", "", &laneTicket{"#412", "github", "https://github.com/a/b/issues/412"}},
		"the issue a PR closes":     {&LaneState{Issue: 412, Review: 3, URL: "https://github.com/a/b/pull/3"}, "x", "", &laneTicket{"#412", "github", ""}},
		"a PR's branch names it":    {&LaneState{Review: 3, URL: "https://github.com/a/b/pull/3"}, "tom/eng-14-logout", "ENG", &laneTicket{"ENG-14", "linear", ""}},
		"a fork's PR, detached":     {&LaneState{Review: 3, Branch: "eng-14"}, "", "ENG", &laneTicket{"ENG-14", "linear", ""}},
		"no state at all":           {nil, "ENG-14", "ENG", &laneTicket{"ENG-14", "linear", ""}},
		"another team's id":         {&LaneState{}, "tom/seng-14-logout", "ENG", nil},
		"a longer word":             {&LaneState{}, "eng-14b", "ENG", nil},
		"a GitHub repo has no team": {&LaneState{}, "tom/eng-14-logout", "", nil},
		"a lane under a name":       {&LaneState{}, "fix-today", "ENG", nil},
	} {
		got := ticketOf(tc.st, tc.branch, tc.team)
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// linkLane is a lane of a repo whose origin is on GitHub and whose tickets are where toml says.
func linkLane(t *testing.T, toml string, st LaneState) Lane {
	t.Helper()
	w := newLaneWorld(t)
	writeToml(t, w.repo, "name = \"r\"\n"+toml)
	if err := w.new("one"); err != nil {
		t.Fatal(err)
	}
	git(t, w.repo, "remote", "set-url", "origin", "git@github.com:Acme/App.git")
	if err := updateState(func(s *State) {
		e := s.Lanes[norm(w.lanePath("one"))]
		e.Ticket, e.Issue, e.URL, e.Proof = st.Ticket, st.Issue, st.URL, st.Proof
	}); err != nil {
		t.Fatal(err)
	}
	lane, err := findLane("one")
	if err != nil {
		t.Fatal(err)
	}
	return lane
}

func TestOpenTicketAsksForAMissingPageOnce(t *testing.T) {
	page := "https://linear.app/acme/issue/ENG-12/login"
	lane := linkLane(t, linearToml, LaneState{Ticket: "ENG-12"})
	tr := useAskedTracker(t, Issue{Ticket: "ENG-12", URL: page})
	o := useOpener(t, false)
	for i := 0; i < 2; i++ {
		lane, _ = findLane("one")
		if said, err := openTicket(lane); err != nil || said != "opened ENG-12 in Linear" {
			t.Fatalf("%q %v", said, err)
		}
	}
	if len(tr.asked) != 1 || strings.Join(o.pages, " ") != page+" "+page {
		t.Errorf("asked %v, opened %v", tr.asked, o.pages)
	}
}

// The ticket a branch names is only opened: the lane's record stays without one,
// so nothing is posted to a ticket kitt guessed.
func TestOpenTicketOfABranchIsNotKept(t *testing.T) {
	lane := linkLane(t, linearToml, LaneState{URL: "https://github.com/Acme/App/pull/3"})
	lane.Branch = "tom/eng-14-logout"
	useAskedTracker(t, Issue{Ticket: "ENG-14", URL: "https://linear.app/acme/issue/ENG-14"})
	o := useOpener(t, true)
	if _, err := openTicket(lane); err != nil || len(o.apps) != 1 || o.apps[0] != "linear://acme/issue/ENG-14" {
		t.Fatalf("%+v %v", o, err)
	}
	if e := loadState().Lanes[lane.key()]; e.Ticket != "" || e.URL != "https://github.com/Acme/App/pull/3" || laneIssue(lane) != "" {
		t.Errorf("kept on the lane: %+v", e)
	}
}

func TestOpenTicketOnGitHubAndWithoutOne(t *testing.T) {
	lane := linkLane(t, "", LaneState{Issue: 412, URL: "https://github.com/Acme/App/issues/412"})
	o := useOpener(t, true)
	if said, err := openTicket(lane); err != nil || said != "opened #412 on GitHub" || len(o.apps) != 0 || len(o.pages) != 1 {
		t.Errorf("%q %v %+v", said, err, o)
	}
	useFakeProgram(t, "gh", fakeProgram{Replies: []fakeReply{{"", `{"number":3,"url":"https://github.com/Acme/App/pull/3","state":"OPEN","closingIssuesReferences":[]}`}}})
	lane.State = &LaneState{}
	if _, err := openTicket(lane); err == nil || !strings.Contains(err.Error(), "has no ticket") {
		t.Errorf("no ticket: %v", err)
	}
}

// fakeGh puts a gh on PATH that writes its arguments down.
func fakeGh(t *testing.T) func() string {
	t.Helper()
	return useFakeProgram(t, "gh", fakeProgram{})
}

func TestPullRequestOpensWhereTheTrackerIs(t *testing.T) {
	lane := linkLane(t, linearToml, LaneState{})
	gh := fakeGh(t)
	repo := RepoRef{Name: "r", Path: lane.Main}
	o := useOpener(t, false)
	if said, err := openPullRequest(repo, "21", false); err != nil || said != "opened PR #21 in Linear" {
		t.Fatalf("%q %v", said, err)
	}
	if len(o.pages) != 1 || o.pages[0] != "https://linear.review/Acme/App/pull/21" || gh() != "" {
		t.Errorf("a Linear repo's PR is on linear.review, its name as origin writes it: %v, gh %q", o.pages, gh())
	}
	if said, err := openPullRequest(repo, "21", true); err != nil || said != "opened PR #21 on GitHub" || gh() != "pr view 21 --web" {
		t.Errorf("--github: %q %v gh %q", said, err, gh())
	}

	writeToml(t, lane.Main, "name = \"r\"\n")
	o = useOpener(t, true)
	if said, err := openPullRequest(repo, "22", false); err != nil || said != "opened PR #22 on GitHub" || len(o.apps)+len(o.pages) != 0 {
		t.Errorf("a GitHub repo: %q %v %+v", said, err, o)
	}
	if !strings.HasSuffix(gh(), "pr view 22 --web") {
		t.Errorf("gh %q", gh())
	}
}

func drawSheet(t *testing.T, issue string, at time.Time, names ...string) string {
	t.Helper()
	dir := filepath.Join(sheetsDir("r"), issue)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTicketPage(t *testing.T) {
	lane := linkLane(t, "", LaneState{Issue: 12})
	if got := ticketPage(lane.Main, &laneTicket{ID: "#12", On: "github"}, nil); got != "https://github.com/Acme/App/issues/12" {
		t.Errorf("a GitHub issue: %q", got)
	}
	if got := pullsPage(lane.Main, false); got != "https://github.com/Acme/App/pull/" {
		t.Errorf("a GitHub repo's pull requests: %q", got)
	}
	eng := &laneTicket{ID: "ENG-1", On: "linear"}
	if got := ticketPage(lane.Main, eng, &linkedTicket{ID: "ENG-1", URL: "https://linear.app/a/issue/ENG-1"}); got != "https://linear.app/a/issue/ENG-1" {
		t.Errorf("as the tracker said: %q", got)
	}
	if got := ticketPage(lane.Main, eng, &linkedTicket{ID: "ENG-2", URL: "https://linear.app/a/issue/ENG-2"}); got != "" {
		t.Errorf("another ticket's page: %q", got)
	}
}

func TestProofOpensTheNewestSheet(t *testing.T) {
	run := t.TempDir()
	if err := os.WriteFile(filepath.Join(run, "index.html"), []byte("page"), 0o644); err != nil {
		t.Fatal(err)
	}
	ran := time.Now().Add(-time.Hour)
	lane := linkLane(t, linearToml, LaneState{Ticket: "ENG-12", Proof: &ProofState{Dir: run, Status: "pass", Started: ran}})
	o := useOpener(t, true)
	last := func() string {
		if len(o.pages) == 0 {
			return ""
		}
		return o.pages[len(o.pages)-1]
	}

	if said, err := openProof(lane, false); err != nil || last() != filepath.Join(run, "index.html") || said != "opened the proof of one" {
		t.Errorf("no sheet: the run's page: %q %q %v", said, last(), err)
	}

	// Version 10 is newer than 9; a grid render and other files are no version.
	dir := drawSheet(t, "ENG-12", time.Now(), "ENG-12-v9.png", "ENG-12-v10.png", "ENG-12-v11.grid.png", "ENG-12-v12.png.html", "proof-v13.png")
	if said, err := openProof(lane, false); err != nil || last() != filepath.Join(dir, "ENG-12-v10.png") || said != "opened proof sheet v10 of one" {
		t.Errorf("the newest sheet: %q %q %v", said, last(), err)
	}
	drawSheet(t, "ENG-12", time.Now(), "ENG-12-v10.html")
	if _, err := openProof(lane, false); err != nil || last() != filepath.Join(dir, "ENG-12-v10.html") {
		t.Errorf("a version's page comes before its PNG: %q %v", last(), err)
	}
	if err := os.Remove(filepath.Join(dir, "ENG-12-v10.html")); err != nil {
		t.Fatal(err)
	}
	if _, err := openProof(lane, true); err != nil || last() != filepath.Join(run, "index.html") {
		t.Errorf("--run: the run's page: %q %v", last(), err)
	}

	// A run after the sheet was drawn: the sheet still opens, and says so.
	drawSheet(t, "ENG-12", ran.Add(-time.Hour), "ENG-12-v10.png")
	if said, err := openProof(lane, false); err != nil || last() != filepath.Join(dir, "ENG-12-v10.png") || !strings.Contains(said, "drawn before the last run") {
		t.Errorf("an older sheet: %q %v", said, err)
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if s := laneStatusOf(lane, cfg, nil); s.Tracker != "linear" || s.Pulls != "https://linear.review/Acme/App/pull/" || s.Ticket == nil || s.Ticket.ID != "ENG-12" || s.Proof == nil ||
		s.Proof.Sheet != 10 || !s.Proof.SheetOld || !s.Proof.Stale || s.Proof.Status != "pass" {
		t.Errorf("status --json: %+v %+v", s, s.Proof)
	}

	// A sheet outlives the run: it opens from a lane that has none.
	_ = updateState(func(s *State) { s.Lanes[lane.key()].Proof = nil })
	lane, _ = findLane("one")
	if said, err := openProof(lane, false); err != nil || said != "opened proof sheet v10 of one" {
		t.Errorf("a sheet without a run: %q %v", said, err)
	}
	if _, err := openProof(lane, true); err == nil || !strings.Contains(err.Error(), "no proof yet") {
		t.Errorf("--run without a run: %v", err)
	}
}

// The row's links go where the repo's tracker is, and the cells name them.
func TestRowLinksFollowTheTracker(t *testing.T) {
	rows := map[string]Row{}
	for _, s := range buildView(contractInput()).Sections {
		for _, r := range s.Rows {
			rows[r.ID] = r
		}
	}
	action := func(row, id string) Action {
		for _, a := range rows[row].Actions {
			if a.ID == id {
				return a
			}
		}
		return Action{}
	}
	args := func(a Action) string { return a.Key + " " + strings.Join(a.Args, " ") }

	const gh, lin = "lane:shop/412-checkout", "lane:app/eng-14-logout"
	for id, want := range map[string]string{"ticket": "issue", "pr": "github"} {
		if c := rows[gh].Cells[id]; c.Action != want {
			t.Errorf("GitHub lane, %s: %+v", id, c)
		}
	}
	if a := action(gh, "github"); args(a) != "L open --pr 77 --repo shop" || a.Label != "PR on GitHub" {
		t.Errorf("GitHub lane's PR: %+v", a)
	}
	if action(gh, "linear-pr").ID != "" {
		t.Error("a GitHub lane has no link to Linear")
	}

	for id, want := range map[string]string{"ticket": "issue", "pr": "linear-pr", "proof": "proof"} {
		if c := rows[lin].Cells[id]; c.Action != want {
			t.Errorf("Linear lane, %s: %+v", id, c)
		}
	}
	if c := rows[lin].Cells["ticket"]; c.Text != "ENG-14" || c.State != "linear" {
		t.Errorf("the ticket its branch names: %+v", c)
	}
	if a := action(lin, "issue"); args(a) != "l open --ticket app/eng-14-logout" {
		t.Errorf("Linear lane's ticket: %+v", a)
	}
	if a := action(lin, "linear-pr"); args(a) != "L open --pr 21 --repo app" || a.Label != "PR in Linear" {
		t.Errorf("Linear lane's PR: %+v", a)
	}
	if a := action(lin, "github"); args(a) != " open --pr 21 --repo app --github" {
		t.Errorf("GitHub stays the second way: %+v", a)
	}
	if a := action(lin, "proof"); a.Label != "proof sheet" || !a.Enabled || !strings.Contains(a.Detail, "before the last run") {
		t.Errorf("a sheet: %+v", a)
	}
	if a := action(lin, "proof-run"); args(a) != " proof open app/eng-14-logout --run" {
		t.Errorf("the run's page: %+v", a)
	}

	// A lane whose pull request has no ticket says so, and the cell takes one; the PR keeps its own column.
	in := contractInput()
	for i := range in.Lanes {
		if in.Lanes[i].View.Name == "eng-14-logout" {
			in.Lanes[i].View.Branch, in.Lanes[i].View.PR.Branch = "tom/logout", "tom/logout"
			in.Lanes[i].View.Linked = &linkedTicket{}
		}
	}
	for _, s := range buildView(in).Sections {
		for _, r := range s.Rows {
			if c := r.Cells["ticket"]; r.ID == lin && (c.Text != "no ticket" || c.Action != "set-ticket" || r.Cells["pr"].Action != "linear-pr") {
				t.Errorf("no ticket, a PR: %+v", c)
			}
		}
	}

	in = contractInput()
	in.PRs = append(in.PRs, prRow{Repo: "app", PR: &PR{Number: 39, State: "OPEN"}})
	for _, s := range buildView(in).Sections {
		for _, r := range s.Rows {
			if r.ID == "pr:app#39" && (r.Cells["number"].Action != "linear-pr" || len(r.Actions) != 4) {
				t.Errorf("a PR row of a Linear repo: %+v", r)
			}
			if r.ID == "mine:someone/tool#5" && r.Cells["ref"].Action != "github" {
				t.Errorf("a PR of a repo kitt does not know: %+v", r.Cells["ref"])
			}
		}
	}
}

func TestSendToLinearAgainOnceItHasStarted(t *testing.T) {
	const link = "linear://acme/issue/ENG-12"
	type look struct {
		running bool
		titles  []string
	}
	for name, c := range map[string]struct {
		looks []look
		sent  int
	}{
		"it runs already":            {[]look{{true, []string{"ENG-1 Old"}}}, 1},
		"it runs without a window":   {[]look{{true, nil}}, 1},
		"it starts":                  {[]look{{false, nil}, {true, nil}, {true, []string{"Linear"}}, {true, []string{"", "ENG-1 Old"}}}, 2},
		"it never gets to show more": {[]look{{false, nil}, {true, []string{"Linear"}}}, 1},
	} {
		sent, n := 0, 0
		err := sendToLinear(link, func(got string) error {
			if got != link {
				t.Errorf("%s: sent %q", name, got)
			}
			sent++
			return nil
		}, func() (bool, []string) {
			l := c.looks[min(n, len(c.looks)-1)]
			n++
			return l.running, l.titles
		}, 500*time.Millisecond)
		if err != nil || sent != c.sent {
			t.Errorf("%s: sent %d times, want %d (%v)", name, sent, c.sent, err)
		}
	}
}
