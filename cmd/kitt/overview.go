package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// kitt overview is the view as text, for an agent (or a person) that starts
// without knowing anything. What a row's state is was decided in the view: here
// the rows are only sorted by whose turn it is, and what contradicts itself is
// put first.

// overviewTurns are the groups after the contradictions, in the order they are read.
var overviewTurns = []struct{ on, title string }{
	{turnYou, "your turn"},
	{turnLane, "a lane's turn"},
	{turnCI, "CI's turn"},
	{turnOthers, "waits for something else"},
	{"over", "merged or closed"},
	{"", "not started"},
}

// overviewOpen is how many tickets nobody started get a line.
const overviewOpen = 8

type overviewLine struct{ ticket, pr, status, about string }

func cmdOverview(args []string) error {
	rest, opts := flags(args, "all", "fresh")
	repo := strings.Join(rest, "")
	if repo != "" {
		found, err := findRepo(repo)
		if err != nil {
			return err
		}
		repo = found.Name
	} else if opts["all"] == "" {
		if lane, err := findLane("."); err == nil {
			repo = lane.Repo
		}
	}
	printOverview(os.Stdout, overviewView(opts["fresh"] != "", time.Now()), repo)
	return nil
}

// overviewView is the view the dashboard shows when kitt serve keeps it
// current, else one read now.
func overviewView(fresh bool, now time.Time) View {
	if !fresh && servePID() > 0 {
		var v View
		if data, err := os.ReadFile(uiFile("view.json")); err == nil && json.Unmarshal(data, &v) == nil && v.V == viewVersion && v.Ready {
			// An unchanged view is written again every 20 seconds: an older one has no kitt serve behind it.
			if at, err := time.Parse(time.RFC3339, v.GeneratedAt); err == nil && now.Sub(at) < time.Minute && saysTurns(v) {
				return v
			}
		}
	}
	return viewNow()
}

// saysTurns is false for a view an older kitt serve wrote, one that does not
// say whose turn it is yet: a row that is somebody's next step always does.
func saysTurns(v View) bool {
	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			if s := r.Cells["status"]; s.On == "" && (s.State == "me" || s.State == "ready") {
				return false
			}
		}
	}
	return true
}

// printOverview prints one repo's part of the view, or all of it for "".
func printOverview(w io.Writer, v View, repo string) {
	if at, err := time.Parse(time.RFC3339, v.GeneratedAt); err == nil {
		fmt.Fprintf(w, "as of %s (kitt overview --fresh reads GitHub and the tracker again)\n", at.Local().Format("15:04:05"))
	}
	for _, s := range v.Header.Sources {
		if !s.OK {
			fmt.Fprintf(w, "%s cannot be read here: what it knows is missing below\n", s.Name)
		}
	}
	others := map[string]string{}
	for _, sec := range v.Sections {
		if sec.Kind == "repo-prs" {
			others[sec.Parent] = sec.Title
		}
	}
	for _, sec := range v.Sections {
		if sec.Kind == "repo-prs" || repo != "" && sec.ID != "repo:"+repo {
			continue
		}
		var meta []string
		for _, m := range sec.Meta {
			// How many wait for you is counted by the groups below.
			if m.Tone == toneDim {
				meta = append(meta, m.Text)
			}
		}
		fmt.Fprintf(w, "\n%s\n", strings.Join(append([]string{sec.Title}, meta...), " · "))
		if printTurns(w, sec) == 0 {
			fmt.Fprintln(w, "  nothing under way")
		}
		if o := others[sec.ID]; o != "" {
			fmt.Fprintf(w, "  + %s nobody here has a lane or ticket for\n", o)
		}
	}
	fmt.Fprintln(w, "\nstart a lane: kitt new <ticket> · kitt pr <number> · its agent: kitt agent <lane> · remove a merged one: kitt rm <lane>")
}

func printTurns(w io.Writer, sec Section) (printed int) {
	groups := map[string][]overviewLine{}
	var odd []overviewLine
	for _, r := range sec.Rows {
		status, ok := r.Cells["status"]
		// The main checkout and stray worktrees are no work, a parent ticket that only
		// groups its sub-issues and a finished ticket say nothing of their own.
		if !ok || r.Kind == "main" || r.Kind == "worktree" || strings.HasPrefix(r.ID, "ticket:"+sec.ID+"/") || r.Kind == "ticket" && ticketOver(r) {
			continue
		}
		line := lineOf(r)
		if why := contradiction(r); why != "" {
			line.status = why
			odd = append(odd, line)
			continue
		}
		on := status.On
		if status.State == "merged" || status.State == "closed" {
			on = "over"
		}
		groups[on] = append(groups[on], line)
	}
	if len(odd) > 0 {
		printGroup(w, "does not fit together", odd, 0)
	}
	printed = len(odd)
	for _, turn := range overviewTurns {
		list, more := groups[turn.on], 0
		printed += len(list)
		if turn.on == "" && len(list) > overviewOpen {
			list, more = list[:overviewOpen], len(list)-overviewOpen
		}
		if len(list) > 0 {
			printGroup(w, turn.title, list, more)
		}
	}
	return printed
}

func ticketOver(r Row) bool {
	s := r.Cells["state"].State
	return s == "done" || s == "canceled"
}

// contradiction says what does not fit together on a row, "" when all of it does.
func contradiction(r Row) string {
	pr, ticket, status := r.Cells["pr"], r.Cells["state"], r.Cells["status"]
	known := ticket.State != "" && ticket.State != "none"
	switch {
	case r.Kind == "ticket" && status.State == "ready", r.Kind != "ticket" && pr.State == "merged" && known && !ticketOver(r):
		if pr.State != "merged" {
			return "sub-issues done, ticket still " + ticket.Text
		}
		return "merged, ticket still " + ticket.Text
	case r.Kind != "ticket" && ticketOver(r) && (pr.State == "open" || pr.State == "draft"):
		return "ticket " + ticket.Text + ", pull request still open"
	case status.State == "ready" && status.On == turnYou && r.Cells["kin"].State == "blocked":
		return status.Text + ", but its ticket is blocked"
	}
	return ""
}

func lineOf(r Row) overviewLine {
	c := r.Cells
	l := overviewLine{pr: c["pr"].Text, status: c["status"].Text}
	if s := c["ticket"].State; s == "github" || s == "linear" {
		l.ticket = c["ticket"].Text
	}
	if s := c["pr"].State; (s == "merged" || s == "closed" || s == "draft") && !strings.HasPrefix(l.status, s) && l.status != "PR "+s {
		l.pr += " " + s
	}
	// The key that opens the proof means nothing outside the dashboard.
	l.status = strings.TrimSuffix(l.status, " · p")
	var about []string
	if r.Kind == "lane" {
		_, name, _ := strings.Cut(r.ID, "/")
		about = append(about, "lane "+name, map[string]string{"blocked": "agent asks", "done": "agent finished", "working": "agent working", "idle": "agent idle"}[c["agent"].State])
		if l.status == "" {
			l.status = "working"
		}
		if c["git"].State == "dirty" {
			about = append(about, "uncommitted changes")
		}
	} else if r.Kind == "mine" {
		about = append(about, strings.TrimPrefix(r.ID, "mine:"))
	} else if r.Kind == "pr" {
		about = append(about, "no lane")
	}
	about = append(about, c["kin"].Text, shorten(c["title"].Text, 50))
	for _, a := range about {
		if a != "" {
			l.about += " · " + a
		}
	}
	l.about = strings.TrimPrefix(l.about, " · ")
	return l
}

func printGroup(w io.Writer, title string, list []overviewLine, more int) {
	fmt.Fprintf(w, "  %s (%d)\n", title, len(list)+more)
	wide := [3]int{}
	for _, l := range list {
		for i, text := range []string{l.ticket, l.pr, l.status} {
			wide[i] = max(wide[i], utf8.RuneCountInString(text))
		}
	}
	for _, l := range list {
		out := "   "
		for i, text := range []string{l.ticket, l.pr, l.status} {
			if wide[i] > 0 {
				out += " " + text + strings.Repeat(" ", wide[i]-utf8.RuneCountInString(text)) + " "
			}
		}
		fmt.Fprintln(w, strings.TrimRight(out+" "+l.about, " "))
	}
	if more > 0 {
		fmt.Fprintf(w, "    + %d more: kitt backlog\n", more)
	}
}
