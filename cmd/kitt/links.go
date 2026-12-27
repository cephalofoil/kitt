package main

import (
	"cmp"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Where a lane's ticket, pull request and proof open. One rule for the CLI and
// every UI: a ticket and a pull request open where the repo's [tracker] is. In a
// Linear repo that is Linear (its desktop app when there is one, else the same
// page in the browser), in a GitHub repo GitHub.

// openPage and openApp are swapped in tests: nothing in a test opens a window.
// openApp says whether an app took the link.
var (
	openPage = openFile
	openApp  = openLinearApp
)

// openLink opens a web page, a Linear one in Linear's desktop app when the
// machine has it.
func openLink(page string) error {
	if link := linearAppURL(page); link != "" && openApp(link) {
		return nil
	}
	return openPage(page)
}

// linearAppURL is a Linear page as a link of the desktop app, "" for any other
// page: linear://<path> is https://linear.app/<path> there, and linear.review
// (Linear's address for a GitHub pull request) is its /review.
func linearAppURL(page string) string {
	u, err := url.Parse(page)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	path := strings.TrimPrefix(u.EscapedPath(), "/")
	if path == "" {
		return ""
	}
	switch u.Host {
	case "linear.app":
	case "linear.review":
		path = "review/" + path
	default:
		return ""
	}
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		path += "#" + u.EscapedFragment()
	}
	return "linear://" + path
}

// openLinearApp hands a linear:// link to the app registered for it. Each system
// is asked first whether there is one: an unknown scheme is a dialog on Windows.
func openLinearApp(link string) bool {
	switch runtime.GOOS {
	case "darwin":
		// `open` itself fails when no app claims the scheme.
		_, err := runTimeout("", 10*time.Second, "open", link)
		return err == nil
	case "windows":
		if _, err := runTimeout("", 5*time.Second, "reg", "query", `HKCR\linear\shell\open\command`); err != nil {
			return false
		}
		return sendToLinear(link, openFile, func() (bool, []string) { return appWindows("Linear.exe") }, 15*time.Second) == nil
	default:
		app, err := runTimeout("", 5*time.Second, "xdg-mime", "query", "default", "x-scheme-handler/linear")
		if err != nil || strings.TrimSpace(app) == "" {
			return false
		}
	}
	return openFile(link) == nil
}

// sendToLinear hands the app a link. An app that has to start first often drops
// it and shows the page it was closed on, so the link goes again once a window
// names a page. windows says whether the app runs and what its windows are called.
func sendToLinear(link string, send func(string) error, windows func() (bool, []string), limit time.Duration) error {
	running, _ := windows()
	if err := send(link); err != nil || running {
		return err
	}
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		_, titles := windows()
		for _, title := range titles {
			// "Linear" is the window before it has loaded anything.
			if title != "" && title != "Linear" {
				return send(link)
			}
		}
	}
	return nil
}

func isLinearPage(page string) bool {
	u, err := url.Parse(page)
	return err == nil && u.Scheme == "https" && u.Host == "linear.app"
}

// --- the ticket --------------------------------------------------------------------

// laneTicket is a lane's ticket: its id as its tracker names it (ENG-123, #412),
// where it is (linear, github), and its page, "" when the tracker has to be asked.
type laneTicket struct {
	ID  string
	On  string
	URL string
}

// linearTeam is the team's key in a Linear repo, "" in any other.
func (t TrackerCfg) linearTeam() string {
	if !t.linear() {
		return ""
	}
	return t.Team
}

// ticketOf is the ticket a lane is for, nil without one. A lane made from a pull
// request knows none: in a Linear repo (team is its key) the branch names it, the
// way Linear itself links the two. That one is for showing and opening only:
// what kitt posts and ships goes by the lane's own ticket.
func ticketOf(st *LaneState, branch, team string) *laneTicket {
	if t := ownTicket(st); t != nil {
		return t
	}
	if st != nil {
		branch = cmp.Or(branch, st.Branch)
	}
	if id := ticketInBranch(branch, team); id != "" {
		return &laneTicket{ID: id, On: "linear"}
	}
	return nil
}

// ownTicket is the ticket or issue a lane was made for, nil without one.
func ownTicket(st *LaneState) *laneTicket {
	switch {
	case st == nil:
		return nil
	case st.Issue > 0:
		t := &laneTicket{ID: "#" + strconv.Itoa(st.Issue), On: "github"}
		// A pull request's lane holds the PR's address, not the issue's.
		if strings.Contains(st.URL, "/issues/") {
			t.URL = st.URL
		}
		return t
	case st.Ticket != "":
		t := &laneTicket{ID: st.Ticket, On: "linear"}
		if isLinearPage(st.URL) {
			t.URL = st.URL
		}
		return t
	}
	return nil
}

// shownTicket is the ticket a lane's row shows: its own, else the one the
// tracker links to its pull request, else the one its branch names.
func shownTicket(row LaneView, team string) *laneTicket {
	if t := ownTicket(row.State); t != nil {
		return t
	}
	if row.Linked.known() {
		return &laneTicket{ID: row.Linked.ID, On: row.Linked.On, URL: row.Linked.URL}
	}
	return ticketOf(row.State, row.Branch, team)
}

// ticketInBranch is the team's ticket a branch names: tom/eng-12-login is ENG-12.
func ticketInBranch(branch, team string) string {
	if team == "" {
		return ""
	}
	m := regexp.MustCompile(`(?i)(?:^|[^a-z0-9])` + regexp.QuoteMeta(team) + `-([1-9]\d*)(?:$|[^a-z0-9])`).FindStringSubmatch(branch)
	if m == nil {
		return ""
	}
	return strings.ToUpper(team) + "-" + m[1]
}

// openTicket opens the lane's ticket and says what it opened.
func openTicket(lane Lane) (string, error) {
	cfg := loadRepoConfig(lane.Main, lane.Path)
	team := cfg.Tracker.linearTeam()
	row := LaneView{Lane: lane}
	if ownTicket(lane.State) == nil {
		row.Linked = laneLinked(lane, cfg)
	}
	t := shownTicket(row, team)
	if t == nil {
		return "", fail("%s has no ticket: kitt ticket <issue> gives it one", lane.Name)
	}
	if t.On == "github" {
		if t.URL != "" {
			return "opened " + t.ID + " on GitHub", openLink(t.URL)
		}
		if _, err := run(lane.Main, "gh", "issue", "view", strings.TrimPrefix(t.ID, "#"), "--web"); err != nil {
			return "", err
		}
		return "opened " + t.ID + " on GitHub", nil
	}
	if t.URL == "" {
		page, err := askTicketPage(lane, cfg, t.ID)
		if err != nil {
			return "", err
		}
		t.URL = page
	}
	return "opened " + t.ID + " in Linear", openLink(t.URL)
}

// askTicketPage asks Linear for a ticket's page, and keeps it on the lane when
// the ticket is the lane's own.
func askTicketPage(lane Lane, cfg RepoConfig, id string) (string, error) {
	if !cfg.Tracker.linear() {
		return "", fail("kitt does not know %s's page: with [tracker] kind = \"linear\" it asks Linear", id)
	}
	tr, err := trackerFor(cfg, lane.Path)
	if err != nil {
		return "", err
	}
	issue, err := tr.issue(id)
	if err != nil {
		return "", err
	}
	if !isLinearPage(issue.URL) {
		return "", fail("Linear gave no page for %s", id)
	}
	_ = updateState(func(s *State) {
		if e := s.Lanes[lane.key()]; e != nil && e.Ticket == id {
			e.URL = issue.URL
		}
	})
	return issue.URL, nil
}

// --- the pull request ----------------------------------------------------------------

// pullsPage is what a pull request's number is put behind to have its page: on
// Linear's review pages in a Linear repo, else on GitHub. "" without a GitHub remote.
func pullsPage(path string, linear bool) string {
	slug := remoteSlug(path)
	switch {
	case slug == "":
		return ""
	case linear:
		return "https://linear.review/" + slug + "/pull/"
	}
	return "https://github.com/" + slug + "/pull/"
}

// ticketPage is a ticket's page as far as kitt knows it without asking, else "".
func ticketPage(path string, t *laneTicket, linked *linkedTicket) string {
	switch {
	case t.URL != "":
		return t.URL
	case linked.known() && linked.ID == t.ID && linked.URL != "":
		return linked.URL
	}
	if slug := remoteSlug(path); t.On == "github" && slug != "" {
		return "https://github.com/" + slug + "/issues/" + strings.TrimPrefix(t.ID, "#")
	}
	return ""
}

// openPullRequest opens a repo's pull request where its tracker is: on Linear's
// review page, or on GitHub (always with github). It says what it opened.
func openPullRequest(repo RepoRef, number string, github bool) (string, error) {
	if !github && loadRepoConfig(repo.Path, "").Tracker.linear() {
		if pulls := pullsPage(repo.Path, true); pulls != "" && isNumber(number) {
			return "opened PR #" + number + " in Linear", openLink(pulls + number)
		}
	}
	if _, err := run(repo.Path, "gh", "pr", "view", number, "--web"); err != nil {
		return "", err
	}
	return "opened PR #" + number + " on GitHub", nil
}

// --- the proof -----------------------------------------------------------------------

// drawnSheet is a proof sheet as kitt drew it: one version, its page when there
// is one, else its PNG.
type drawnSheet struct {
	Path    string
	Version int
	At      time.Time
}

// olderThan says whether the lane ran a proof after the sheet was drawn.
func (s *drawnSheet) olderThan(p *ProofState) bool {
	return s != nil && p != nil && p.Started.After(s.At)
}

var drawnName = regexp.MustCompile(`^(.+)-v(\d+)\.(png|html)$`)

// laneSheet is the newest drawn proof sheet of the lane's ticket, nil without
// one. A sheet's folder outlives the run it shows, so a lane may have a sheet
// and no run.
func laneSheet(lane Lane, team string) *drawnSheet {
	t := ticketOf(lane.State, lane.Branch, team)
	if t == nil {
		return nil
	}
	name := issueFolder(t.ID)
	dir := filepath.Join(sheetsDir(lane.Repo), name)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var newest *drawnSheet
	for _, e := range entries {
		// <issue>-v<n>.png or .html; a grid render (<issue>-v<n>.grid.png) is for placing marks.
		m := drawnName.FindStringSubmatch(e.Name())
		if m == nil || m[1] != name {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		// The page comes before its PNG in the folder, and is the one to look through.
		if newest != nil && (n < newest.Version || n == newest.Version && m[3] == "png") {
			continue
		}
		if info, err := e.Info(); err == nil {
			newest = &drawnSheet{Path: filepath.Join(dir, e.Name()), Version: n, At: info.ModTime()}
		}
	}
	return newest
}

// openProof opens the lane's proof: its ticket's newest sheet, else (or with
// lastRun) the page of its last run. It says what it opened.
func openProof(lane Lane, lastRun bool) (string, error) {
	var proof *ProofState
	if entry := loadState().Lanes[lane.key()]; entry != nil {
		proof = entry.Proof
	}
	if !lastRun {
		if sheet := laneSheet(lane, loadRepoConfig(lane.Main, lane.Path).Tracker.linearTeam()); sheet != nil {
			said := "opened proof sheet v" + strconv.Itoa(sheet.Version) + " of " + lane.Name
			if sheet.olderThan(proof) {
				said += ", drawn before the last run (" + ago(proof.Started) + " ago): kitt proof open --run shows that"
			}
			return said, openPage(sheet.Path)
		}
	}
	if proof == nil {
		return "", fail("%s has no proof yet", lane.Name)
	}
	page := filepath.Join(proof.Dir, "index.html")
	if !exists(page) {
		if _, err := proofPage(lane, *proof); err != nil {
			return "", err
		}
	}
	return "opened the proof of " + lane.Name, openPage(page)
}
