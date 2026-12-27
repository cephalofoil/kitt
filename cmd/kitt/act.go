package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"
)

// kitt act runs one action a UI shows, by its id: a row's key or opening, or one
// of the board's. The UI never builds kitt's arguments; the action carries them
// (viewmodel.go). It answers one line of JSON (actResult) and exits 1 when not ok.
//
//   kitt act --action ID --row ROW [--prompt t] [--force]   a row's action
//   kitt act --action refresh | all                          the board's
//   kitt act --action backlog --repo R                       the repo's open issues
//   kitt act --action backlog --repo R --input ENG-123       that one issue, whatever its state
//   kitt act --action new --input "412 web" --repo R [--ticket]
//                                                            how a new lane can open (a menu)
//   kitt act --action new:<n>[:<kind>] --input … --repo R [--ticket] [--prompt t]
//                                                            make it that way

type actResult struct {
	V       int    `json:"v"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Tone    Tone   `json:"tone"`
	Data    any    `json:"data,omitempty"`
}

// phoneData is what a lane sent to the phone answers with: the window shows the
// code to scan, unless the phone is there already (it reloads by itself).
type phoneData struct {
	Kind      string   `json:"kind"`
	Lane      string   `json:"lane"`
	Link      string   `json:"link"`
	Address   string   `json:"address"`
	Connected bool     `json:"connected"`
	Notes     []string `json:"notes"`
	// QR is the code to scan, a row of "0"/"1" per line, quiet border included.
	QR []string `json:"qr"`
}

// forceData asks for a second, plainer yes: what removing would lose.
type forceData struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

type backlogData struct {
	Kind string `json:"kind"`
	Repo string `json:"repo"`
	// State is the tracker's state the list is of (Linear's ready one), "" for every open issue.
	State string `json:"state"`
	// Pattern is the shape of a ticket the list may lack, to look up with --input; "" when it lacks none.
	Pattern string         `json:"pattern"`
	Issues  []backlogEntry `json:"issues"`
}

type backlogEntry struct {
	Arg     string   `json:"arg"`
	Label   string   `json:"label"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	URL     string   `json:"url"`
	Labels  []string `json:"labels"`
	Updated string   `json:"updated"`
	Ticket  bool     `json:"ticket"`
	State   string   `json:"state"`
	// Lane is the row id of the lane the issue is worked in, "" when none.
	Lane string `json:"lane"`
}

type menuData struct {
	Kind  string `json:"kind"`
	Input string `json:"input"`
	Repo  string `json:"repo"`
	Menu  *Menu  `json:"menu"`
}

func cmdAct(args []string) error {
	_, opts := flags(args, "force", "ticket")
	res := act(opts)
	res.V = viewVersion
	if res.Tone == "" {
		res.Tone = toneGood
		if !res.OK {
			res.Tone = toneBad
		}
	}
	data, _ := json.Marshal(res)
	fmt.Println(string(data))
	if !res.OK {
		os.Exit(1)
	}
	return nil
}

func act(opts map[string]string) actResult {
	id := opts["action"]
	switch {
	case id == "":
		return actResult{Message: "act needs --action"}
	case id == "refresh":
		writeNote("refresh.json", "refresh", toneDim)
		poke()
		return actResult{OK: true, Message: "reading the lanes and GitHub again", Tone: toneDim}
	case id == "all":
		prefs := loadPrefs()
		prefs.ShowAll = !prefs.ShowAll
		if err := savePrefs(prefs); err != nil {
			return actResult{Message: err.Error()}
		}
		poke()
		if prefs.ShowAll {
			return actResult{OK: true, Message: "showing every worktree", Tone: toneDim}
		}
		return actResult{OK: true, Message: "showing lanes only", Tone: toneDim}
	case id == "backlog":
		return actBacklog(opts["repo"], strings.TrimSpace(opts["input"]))
	case id == "new":
		return actNewMenu(opts)
	case strings.HasPrefix(id, "new:"):
		return actNew(opts)
	}
	if opts["row"] == "" {
		return actResult{Message: "no action " + id + " without --row"}
	}
	row, action := findAction(opts["row"], id)
	if row == nil {
		return actResult{Message: "no row " + opts["row"] + ": it may be gone, refresh"}
	}
	if action == nil {
		return actResult{Message: "no action " + id + " on " + opts["row"]}
	}
	if !action.Enabled {
		return actResult{Message: action.Why, Tone: toneWarn}
	}
	callArgs := append([]string{}, action.Args...)
	if prompt := opts["prompt"]; prompt != "" && action.ID == "set-ticket" {
		callArgs = append(callArgs, strings.TrimSpace(prompt))
	} else if prompt != "" && action.Ask != "" {
		callArgs = append(callArgs, "--prompt", prompt)
	} else if action.Ask != "" {
		return actResult{Message: action.Ask + " (nothing typed)", Tone: toneWarn}
	}
	if opts["force"] != "" && action.ID == "remove" {
		callArgs = append(callArgs, "--force")
	}
	label := action.Label + " · " + row.Menu.Title
	return runAct(label, action.ID, callArgs)
}

// findAction looks a row's action up in view.json, the view the UI showed; a
// row it does not hold (a lane made a moment ago) is looked for in a view built now.
func findAction(rowID, id string) (*Row, *Action) {
	for _, fresh := range []bool{false, true} {
		var v View
		if fresh {
			v = viewNow()
		} else if data, err := os.ReadFile(uiFile("view.json")); err != nil || json.Unmarshal(data, &v) != nil {
			continue
		}
		for _, sec := range v.Sections {
			for i := range sec.Rows {
				row := &sec.Rows[i]
				if row.ID != rowID {
					continue
				}
				for _, list := range [][]Action{row.Actions, menuActions(row.Menu), graphActions(row.Menu)} {
					for j := range list {
						if list[j].ID == id {
							return row, &list[j]
						}
					}
				}
				if fresh {
					return row, nil
				}
			}
		}
	}
	return nil, nil
}

func menuActions(m *Menu) []Action {
	if m == nil {
		return nil
	}
	return m.Actions
}

// graphActions are what the nodes of a menu's graph open.
func graphActions(m *Menu) []Action {
	if m == nil || m.Graph == nil {
		return nil
	}
	return m.Graph.Actions
}

// runAct runs a kitt call as its own process, says what runs while it does, and
// leaves its result for the status line.
func runAct(label, id string, args []string) actResult {
	writeNote("busy.json", label, toneWarn)
	poke()
	defer func() {
		_ = os.Remove(uiFile("busy.json"))
		poke()
	}()
	exe, _ := os.Executable()
	out, err := exec.Command(exe, args...).CombinedOutput()
	lines := outputLines(string(out))
	last := ""
	if len(lines) > 0 {
		last = lines[len(lines)-1]
	}
	if err != nil && last == "" {
		last = err.Error()
	}
	last = strings.TrimPrefix(last, "kitt: ")

	res := actResult{OK: err == nil, Message: last}
	switch {
	case !res.OK && id == "remove" && strings.Contains(last, "(pass --force"):
		// Removing would lose work: the UI asks again, and plainer.
		reason := strings.TrimSpace(strings.Split(last, " (pass --force")[0])
		res.Message, res.Tone = reason+": nothing removed", toneWarn
		res.Data = forceData{Kind: "force", Reason: reason}
	case res.OK && id == "phone":
		res.Data, res.Message = phoneResult(label, lines)
	}
	if res.Message == "" {
		res.Message = label + " done"
	}
	tone := toneGood
	if !res.OK {
		tone = toneBad
		if res.Tone != "" {
			tone = res.Tone
		}
	}
	writeNote("act.json", res.Message, tone)
	return res
}

func outputLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " "))
		}
	}
	return lines
}

// phoneResult reads what `kitt phone use … --link` printed: notes, whether the
// phone is there (the line before last) and the link it opens (the last).
func phoneResult(label string, lines []string) (phoneData, string) {
	lane := strings.TrimSpace(strings.TrimPrefix(label, "to phone · "))
	data := phoneData{Kind: "phone", Lane: lane, Notes: []string{}, QR: []string{}}
	if len(lines) == 0 {
		return data, "phone → " + lane
	}
	data.Link = strings.TrimSpace(lines[len(lines)-1])
	data.Address = data.Link
	if at := strings.Index(data.Link, "url="); at >= 0 {
		if plain, err := url.QueryUnescape(data.Link[at+4:]); err == nil {
			data.Address = plain
		}
	}
	if len(lines) > 1 {
		data.Connected = strings.TrimSpace(lines[len(lines)-2]) == "true"
	}
	for _, line := range lines[:max(0, len(lines)-2)] {
		if note, ok := strings.CutPrefix(strings.TrimSpace(line), "note"); ok {
			data.Notes = append(data.Notes, strings.TrimSpace(note))
		}
	}
	data.QR = qrBits(data.Link)
	if data.Connected {
		return data, "phone → " + lane + " (reloading)"
	}
	return data, "phone → " + lane + ": scan the code"
}

// qrBits is a text's QR code as rows of 0 and 1, a quiet border of two around it.
func qrBits(text string) []string {
	code, err := qrcode.New(text, qrcode.Low)
	if err != nil {
		return []string{}
	}
	code.DisableBorder = true
	bits := code.Bitmap()
	const quiet = 2
	size := len(bits) + 2*quiet
	rows := make([]string, 0, size)
	for y := 0; y < size; y++ {
		var b strings.Builder
		for x := 0; x < size; x++ {
			bx, by := x-quiet, y-quiet
			if bx >= 0 && by >= 0 && by < len(bits) && bx < len(bits) && bits[by][bx] {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows = append(rows, b.String())
	}
	return rows
}

// --- the backlog and new lanes ------------------------------------------------------

// actBacklog answers with the issues the backlog lists, or with the one named by input.
func actBacklog(repoName, input string) actResult {
	repo, err := findRepo(repoName)
	if err != nil {
		return actResult{Message: err.Error()}
	}
	cfg, dir := configHere(repo, true)
	var issues []Issue
	if input != "" {
		var issue Issue
		issue, err = lookUpIssue(cfg, dir, input)
		issues = []Issue{issue}
	} else {
		issues, err = listIssues(cfg, dir)
	}
	if err != nil {
		return actResult{Message: err.Error()}
	}
	lanes := map[string]string{}
	for _, lane := range allLanes() {
		if lane.Repo != repo.Name || lane.State == nil {
			continue
		}
		if lane.State.Issue > 0 {
			lanes[strconv.Itoa(lane.State.Issue)] = rowID(LaneView{Lane: lane})
		}
		if lane.State.Ticket != "" {
			lanes[strings.ToUpper(lane.State.Ticket)] = rowID(LaneView{Lane: lane})
		}
	}
	data := backlogData{Kind: "backlog", Repo: repo.Name, State: cfg.Tracker.Ready, Issues: []backlogEntry{}}
	if team := cfg.Tracker.linearTeam(); team != "" {
		data.Pattern = "^" + regexp.QuoteMeta(strings.ToUpper(team)) + "-[0-9]+$"
	}
	for _, issue := range issues {
		entry := backlogEntry{Arg: issue.arg(), Label: issue.label(), Title: issue.Title, Body: issue.Body, URL: issue.URL,
			Labels: issue.Labels, Updated: issue.Updated.UTC().Format(time.RFC3339), Ticket: issue.Ticket != "", State: issue.State}
		if entry.Labels == nil {
			entry.Labels = []string{}
		}
		entry.Lane = lanes[strings.ToUpper(issue.arg())]
		data.Issues = append(data.Issues, entry)
	}
	message := countIssues(len(data.Issues), data.State) + " · " + repo.Name
	if input != "" {
		message = issues[0].label() + " · " + issues[0].State
	}
	return actResult{OK: true, Message: message, Tone: toneDim, Data: data}
}

func newRepo(opts map[string]string) (RepoRef, error) {
	return findRepo(opts["repo"])
}

// newMenu is how a lane yet to be made can open, worded for every agent kind.
func newMenu(opts map[string]string) (*Menu, []opening, string, error) {
	input := strings.TrimSpace(opts["input"])
	if input == "" {
		return nil, nil, "", fail("a new lane needs an issue number, a ticket or a name")
	}
	repo, err := newRepo(opts)
	if err != nil {
		return nil, nil, "", err
	}
	asTicket := opts["ticket"] != "" || isTicketKey(input)
	list, chosen := newOpeningsFor(input, repo.Name, blockingLease(repo.Name, ""), asTicket)
	usual := repoUsualKind(repo.Name)
	if usual == "" {
		usual = kindClaude
	}
	menu := &Menu{Title: "new lane " + input, Lines: []string{"in " + repo.Name}, Kinds: installed(), Usual: usual}
	if menu.Kinds == nil {
		menu.Kinds = []string{}
	}
	actions := openingActions(list, chosen, usual, menu.Kinds)
	for i := range actions {
		actions[i].ID = "new:" + strings.TrimPrefix(actions[i].ID, "open:")
	}
	menu.Actions = actions
	return menu, list, repo.Name, nil
}

// isTicketKey says whether typed text is a tracker's key (ENG-123).
func isTicketKey(s string) bool {
	head, tail, ok := strings.Cut(strings.Fields(s + " ")[0], "-")
	if !ok || head == "" || tail == "" || head != strings.ToUpper(head) || !isNumber(tail) {
		return false
	}
	return head[0] >= 'A' && head[0] <= 'Z'
}

func actNewMenu(opts map[string]string) actResult {
	menu, _, repo, err := newMenu(opts)
	if err != nil {
		return actResult{Message: strings.TrimPrefix(err.Error(), "kitt: ")}
	}
	return actResult{OK: true, Message: menu.Title, Tone: toneDim, Data: menuData{Kind: "menu", Input: strings.TrimSpace(opts["input"]), Repo: repo, Menu: menu}}
}

func actNew(opts map[string]string) actResult {
	menu, _, _, err := newMenu(opts)
	if err != nil {
		return actResult{Message: strings.TrimPrefix(err.Error(), "kitt: ")}
	}
	for _, a := range menu.Actions {
		if a.ID != opts["action"] {
			continue
		}
		args := append([]string{}, a.Args...)
		if a.Ask != "" {
			if opts["prompt"] == "" {
				return actResult{Message: a.Ask + " (nothing typed)", Tone: toneWarn}
			}
			args = append(args, "--prompt", opts["prompt"])
		}
		return runAct("new lane "+strings.TrimSpace(opts["input"]), "new", args)
	}
	return actResult{Message: "no opening " + opts["action"] + " for " + opts["input"]}
}
