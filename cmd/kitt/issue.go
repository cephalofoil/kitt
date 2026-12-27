package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// One issue to read, wherever the repo's tracker keeps it: `kitt issue`. An agent
// reads the issue with this instead of gh, which knows nothing of a Linear ticket.

// issueView is `kitt issue --json`.
type issueView struct {
	V           int            `json:"v"`
	ID          string         `json:"id"`
	On          string         `json:"on"` // the tracker: github or linear
	Title       string         `json:"title"`
	State       string         `json:"state"`
	URL         string         `json:"url"`
	Labels      []string       `json:"labels"`
	Description string         `json:"description"`
	Comments    []issueComment `json:"comments"` // newest last
}

type issueComment struct {
	Author  string    `json:"author"`
	Created time.Time `json:"created"`
	Body    string    `json:"body"`
	// Proof: kitt posted it for the change (a test card, a proof sheet, or loose
	// shots). It says what was shown, not what was asked for.
	Proof bool `json:"proof"`
}

// cmdIssue: `kitt issue [issue|lane] [--repo r] [--json]`.
func cmdIssue(args []string) error {
	rest, opts := flags(args, "json")
	if len(rest) > 1 {
		return fail("usage: kitt issue [issue|lane] [--repo r] [--json]")
	}
	cfg, dir, id, err := findIssue(strings.Join(rest, ""), opts["repo"])
	if err != nil {
		return err
	}
	view, err := readIssue(cfg, dir, id)
	if err != nil {
		return err
	}
	if opts["json"] != "" {
		return json.NewEncoder(os.Stdout).Encode(view)
	}
	writeIssue(os.Stdout, view)
	return nil
}

// findIssue resolves what `kitt issue` was given: an issue of the repo, else a
// lane, for its ticket; nothing is the lane the command runs in. It answers with
// the config and the folder to ask the tracker with.
func findIssue(arg, repoFlag string) (RepoConfig, string, string, error) {
	none := func(err error) (RepoConfig, string, string, error) { return RepoConfig{}, "", "", err }
	if arg == "" && repoFlag != "" {
		return none(fail("name the issue: kitt issue <issue> --repo %s", repoFlag))
	}
	repo, repoErr := findRepo(repoFlag)
	if repoFlag != "" && repoErr != nil {
		return none(repoErr)
	}
	name := arg
	if arg != "" && repoErr == nil {
		cfg, dir := configHere(repo, repoFlag != "")
		if cfg.TrackerErr != nil {
			return none(cfg.TrackerErr)
		}
		if id := issueID(arg, cfg); id != "" {
			return cfg, dir, id, nil
		}
		if repoFlag != "" && !strings.Contains(arg, "/") {
			name = repo.Name + "/" + arg
		}
	}

	lane, err := findLane(name)
	if err != nil {
		if arg == "" || repoErr != nil {
			return none(err)
		}
		cfg, dir := configHere(repo, repoFlag != "")
		// Linear reads a ticket of any team; a lane's name that looks like one came first.
		if cfg.Tracker.linear() && ticketID.MatchString(arg) {
			return cfg, dir, strings.ToUpper(arg), nil
		}
		_, shape := issuePattern(cfg)
		return none(fail("%q is no issue of %s (%s) and no lane", arg, repo.Name, shape))
	}
	cfg := loadRepoConfig(lane.Main, lane.Path)
	if cfg.TrackerErr != nil {
		return none(cfg.TrackerErr)
	}
	row := LaneView{Lane: lane}
	if ownTicket(lane.State) == nil {
		row.Linked = laneLinked(lane, cfg)
	}
	t := shownTicket(row, cfg.Tracker.linearTeam())
	if t == nil {
		return none(fail("%s has no ticket: name the issue, or give the lane one with kitt ticket <issue>", lane.Name))
	}
	if (t.On == "linear") != cfg.Tracker.linear() {
		return none(fail("%s is for %s, which is not in %s's tracker (%s)", lane.Name, t.ID, lane.Repo, cfg.Tracker.Kind))
	}
	return cfg, lane.Path, strings.TrimPrefix(t.ID, "#"), nil
}

// issueID is the argument as the repo's tracker takes it, "" when it has not the
// shape of one of the repo's issues: 412 or #412 on GitHub, ENG-123 in any case in Linear.
func issueID(arg string, cfg RepoConfig) string {
	if team := cfg.Tracker.linearTeam(); team != "" {
		if regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(team) + `-\d+$`).MatchString(arg) {
			return strings.ToUpper(arg)
		}
		return ""
	}
	if number := strings.TrimPrefix(arg, "#"); regexp.MustCompile(`^\d+$`).MatchString(number) {
		return number
	}
	return ""
}

// readIssue asks the tracker for an issue and its comments. Comments that could
// not be read are an error: an issue without them may lack what was agreed since.
func readIssue(cfg RepoConfig, dir, id string) (issueView, error) {
	tr, err := trackerFor(cfg, dir)
	if err != nil {
		return issueView{}, err
	}
	issue, err := tr.issue(id)
	if err != nil {
		return issueView{}, err
	}
	view := issueView{V: 1, ID: issue.label(), On: "github", Title: issue.Title, State: issue.State, URL: issue.URL,
		Labels: append([]string{}, issue.Labels...), Description: issue.Body, Comments: []issueComment{}}
	if cfg.Tracker.linear() {
		view.On = "linear"
	} else {
		view.State = strings.ToLower(issue.State) // gh writes OPEN
	}
	ed, ok := tr.(commentEditor)
	if !ok {
		return view, nil
	}
	list, err := ed.comments(id)
	if err != nil {
		return issueView{}, fail("%s was read, its comments were not: %v", view.ID, err)
	}
	for _, c := range list {
		view.Comments = append(view.Comments, issueComment{Author: c.Author, Created: c.Created, Body: c.Body, Proof: isProofComment(c.Body) || cardBranch(c.Body) != ""})
	}
	return view, nil
}

// writeIssue is the issue as text. Others wrote it: escape sequences go, and so
// do HTML comments, which nobody reading the issue on its page sees.
func writeIssue(out io.Writer, v issueView) {
	clean := func(text string) string {
		return strings.TrimSpace(htmlComment.ReplaceAllString(ansi.Strip(text), ""))
	}
	fmt.Fprintf(out, "%s  %s\n", v.ID, clean(v.Title))
	fmt.Fprintf(out, "state   %s\n", clean(v.State))
	if len(v.Labels) > 0 {
		fmt.Fprintf(out, "labels  %s\n", clean(strings.Join(v.Labels, ", ")))
	}
	fmt.Fprintf(out, "url     %s\n\n", clean(v.URL))
	if text := clean(v.Description); text != "" {
		fmt.Fprintln(out, text)
	} else {
		fmt.Fprintln(out, "(no description)")
	}
	if len(v.Comments) == 0 {
		fmt.Fprintln(out, "\n(no comments)")
		return
	}
	for i, c := range v.Comments {
		head := fmt.Sprintf("comment %d of %d", i+1, len(v.Comments))
		if c.Author != "" {
			head += " · " + clean(c.Author)
		}
		if !c.Created.IsZero() {
			head += " · " + c.Created.Local().Format("2006-01-02 15:04")
		}
		if c.Proof {
			head += " · a test card or proof kitt posted, not part of the issue"
		}
		fmt.Fprintf(out, "\n--- %s\n\n%s\n", head, clean(c.Body))
	}
}
