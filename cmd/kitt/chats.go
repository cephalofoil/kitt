package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// The chats of a repo write to each other directly, with their host's own
// messages (Claude Code's SendMessage). kitt only says who is who: which chat
// is the main one, which sits in which lane, and what each is called now. A
// chat's name changes while it runs, so what is kept is its session.

// MainChat is the chat that leads a repo's lanes (/kitt:main).
type MainChat struct {
	Session string    `json:"session"`
	At      time.Time `json:"at"`
}

// chat is a running Claude Code session, as `claude agents --json` lists it.
type chat struct {
	Session string `json:"sessionId"`
	Name    string `json:"name"`
	Cwd     string `json:"cwd"`
	Status  string `json:"status"`
}

// chatRow is a chat with its place: a lane's name, or main.
type chatRow struct {
	Lane   string `json:"lane"`
	Main   bool   `json:"main"`
	Name   string `json:"name"`
	Status string `json:"status"`
	// Self is the chat that asks.
	Self bool `json:"self"`
}

type chatsJSON struct {
	V     int       `json:"v"`
	Repo  string    `json:"repo"`
	Chats []chatRow `json:"chats"`
}

// readChats are the Claude Code sessions running on this machine.
var readChats = func() ([]chat, error) {
	out, err := runTimeout("", 20*time.Second, tool("claude"), "agents", "--json")
	if err != nil {
		return nil, fail("the running chats cannot be read: %v", err)
	}
	var list []chat
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, fail("the running chats cannot be read: %v", err)
	}
	return list, nil
}

func ownSession() string { return os.Getenv("CLAUDE_CODE_SESSION_ID") }

// chatsOf places the chats: the main one first, then those in the lanes. The
// other chats in the main checkout are the person's own and are left out.
func chatsOf(lanes []Lane, main MainChat, chats []chat, self string) []chatRow {
	rows := []chatRow{}
	for _, c := range chats {
		if main.Session != "" && c.Session == main.Session {
			rows = append(rows, chatRow{Main: true, Name: c.Name, Status: c.Status, Self: c.Session == self})
		}
	}
	for _, lane := range lanes {
		if lane.IsMain || !lane.Managed {
			continue
		}
		for _, c := range chats {
			if c.Session != main.Session && within(c.Cwd, lane.Path) && !ownedByDeeper(c.Cwd, lane.Path, lanes) {
				rows = append(rows, chatRow{Lane: lane.Name, Name: c.Name, Status: c.Status, Self: c.Session == self})
			}
		}
	}
	return rows
}

func repoChats(repo RepoRef) ([]chatRow, error) {
	chats, err := readChats()
	if err != nil {
		return nil, err
	}
	state := loadState()
	return chatsOf(lanesOf(repo, state), state.Main[repo.Name], chats, ownSession()), nil
}

// chatRepo is the repo named, else the one of the lane (or main checkout) this runs in.
func chatRepo(name string) (RepoRef, error) {
	if name != "" {
		return findRepo(name)
	}
	lane, err := findLane(".")
	if err != nil {
		return RepoRef{}, err
	}
	return RepoRef{Name: lane.Repo, Path: lane.Main}, nil
}

func cmdChats(args []string) error {
	rest, opts := flags(args, "json")
	repo, err := chatRepo(strings.Join(rest, ""))
	if err != nil {
		return err
	}
	rows, err := repoChats(repo)
	if err != nil {
		return err
	}
	if opts["json"] != "" {
		return json.NewEncoder(os.Stdout).Encode(chatsJSON{V: viewVersion, Repo: repo.Name, Chats: rows})
	}
	printChats(os.Stdout, rows)
	return nil
}

func printChats(w io.Writer, rows []chatRow) {
	if len(rows) == 0 || !rows[0].Main {
		fmt.Fprintln(w, "main chat  none is running: a lane asks the person in its own chat")
	}
	for _, r := range rows {
		place := "lane " + r.Lane
		if r.Main {
			place = "main chat"
		}
		status := r.Status
		if r.Self {
			status = "this chat"
		}
		fmt.Fprintf(w, "%s  %q  %s\n", place, r.Name, status)
	}
}

// pinOwnTerminal puts the terminal this runs in on top of the herdr app's
// sidebar, by the label the app itself keeps a pin in. It says whether it did:
// outside the app there is nothing to pin.
var pinOwnTerminal = func() bool {
	terminal := os.Getenv("HC_TERMINAL_ID")
	if terminal == "" || os.Getenv("KITT_NO_HERDR") != "" {
		return false
	}
	_, err := runTimeout("", 5*time.Second, tool("hc"), "label", terminal, "herdr.pinned=1")
	return err == nil
}

// cmdMain makes the chat it runs in the repo's main chat.
func cmdMain(args []string) error {
	if rest, _ := flags(args); len(rest) > 0 {
		return fail("usage: kitt main (in the chat that is to lead the lanes)")
	}
	lane, err := findLane(".")
	if err != nil {
		return err
	}
	if !lane.IsMain {
		return fail("this is %s: the main chat sits in the main checkout, %s", lane.Name, lane.Main)
	}
	self := ownSession()
	if self == "" {
		return fail("this runs in no Claude Code chat, so there is nobody for the lanes to write to")
	}
	before := loadState().Main[lane.Repo]
	if err := updateState(func(s *State) {
		if s.Main == nil {
			s.Main = map[string]MainChat{}
		}
		s.Main[lane.Repo] = MainChat{Session: self, At: time.Now()}
	}); err != nil {
		return err
	}
	fmt.Printf("this is the main chat of %s now\n", lane.Repo)
	// Once, when it takes the lead: a pin the person took off stays off.
	if before.Session != self && pinOwnTerminal() {
		fmt.Println("it is pinned on top of the herdr app's sidebar")
	}
	chats, err := readChats()
	if err != nil {
		return err
	}
	for _, c := range chats {
		if before.Session != self && c.Session == before.Session {
			fmt.Printf("it takes over from %q, which is still open: tell the person\n", c.Name)
		}
	}
	state := loadState()
	printChats(os.Stdout, chatsOf(lanesOf(RepoRef{Name: lane.Repo, Path: lane.Main}, state), state.Main[lane.Repo], chats, self))
	return nil
}
