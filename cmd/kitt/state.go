package main

import (
	"os"
	"path/filepath"
	"time"
)

// State is what kitt remembers between runs: which worktrees are lanes, the
// slot each holds, and the last check and proof of each.
type State struct {
	Lanes    map[string]*LaneState `json:"lanes"`
	Emulator *EmuState             `json:"emulator,omitempty"`
	// DBOwner is, per repo, the lane whose migrations and seed the local database holds.
	DBOwner map[string]DBOwner `json:"db_owner,omitempty"`
	// DBDump is, per repo, the data dump taken before its first destructive reset.
	DBDump map[string]string `json:"db_dump,omitempty"`
	// Device is the phone on the Wi-Fi: the lane it is sent, and whether it is there.
	Device *DeviceState `json:"device,omitempty"`
	// Main is, per repo, the chat that leads its lanes.
	Main map[string]MainChat `json:"main,omitempty"`
}

// DeviceState is the phone as kitt's relay sees it. The relay listens on Port
// for the network and passes each connection to Target, the Metro of the lane
// the phone is sent; Open is how many connections the phone holds through it.
type DeviceState struct {
	Repo   string    `json:"repo"`
	Lane   string    `json:"lane"`
	Name   string    `json:"name"`
	Target int       `json:"target"`
	Port   int       `json:"port"`
	Host   string    `json:"host"`
	Link   string    `json:"link,omitempty"`
	PID    int       `json:"pid,omitempty"`
	Open   int       `json:"open"`
	Addr   string    `json:"addr,omitempty"`
	Seen   time.Time `json:"seen,omitempty"`
	At     time.Time `json:"at"`
}

// connected says whether the phone holds a connection through the relay now.
func (d *DeviceState) connected() bool {
	return d != nil && d.Open > 0 && processAlive(d.PID)
}

// DBOwner is the lane the local database was last put right for.
type DBOwner struct {
	Lane string    `json:"lane"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

type LaneState struct {
	Repo  string `json:"repo"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Slot  int    `json:"slot"`
	Issue int    `json:"issue,omitempty"`
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	// Ticket is a tracker's identifier (Linear's ENG-123), Branch the branch the
	// lane was made on when it was given one, Prompt what its agent was started with.
	Ticket string `json:"ticket,omitempty"`
	Branch string `json:"branch,omitempty"`
	// Base is the branch the lane was made on when kitt new was given one (a stacked lane): kitt ship targets it.
	Base   string `json:"base,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	// AgentKind is what the lane's agent last started as (claude, opencode), when it was chosen.
	AgentKind string    `json:"agent_kind,omitempty"`
	Created   time.Time `json:"created"`
	// ForkOf is the lane a fork was branched from, ForkBranch that lane's branch.
	ForkOf     string   `json:"fork_of,omitempty"`
	ForkBranch string   `json:"fork_branch,omitempty"`
	Setup      []string `json:"setup,omitempty"`
	// SetupHash is, by app, a hash of the lockfiles its setup last ran against:
	// a lockfile changed since (a rebase, another PR on the review lane) runs it again.
	SetupHash map[string]string `json:"setup_hash,omitempty"`
	// Review is the pull request the lane was made for (kitt review).
	// ReviewLane marks the one review lane per repo older kitts kept, which
	// held every PR in turn; MainConfig a lane that runs on the main
	// checkout's kitt.toml (a fork's PR), as that lane did.
	Review     int  `json:"review,omitempty"`
	ReviewLane bool `json:"review_lane,omitempty"`
	MainConfig bool `json:"main_config,omitempty"`
	// Apps are the apps this lane is about; empty means the repo's usual ones.
	Apps []string `json:"apps,omitempty"`
	// Phone is the address of this machine the lane's phone Metro was started
	// for, PhonePane the herdr pane it runs in.
	Phone     string       `json:"phone,omitempty"`
	PhonePane string       `json:"phone_pane,omitempty"`
	Checks    *CheckResult `json:"checks,omitempty"`
	Proof     *ProofState  `json:"proof,omitempty"`
	// Card is the lane's test card on its ticket (kitt card).
	Card *CardState `json:"card,omitempty"`
	// Dev is how each app's dev server was last started, by app name.
	Dev map[string]DevStart `json:"dev,omitempty"`
	// Hosted is set while the lane's apps were started with --hosted against a hosted database.
	Hosted *HostedState `json:"hosted,omitempty"`
	// Open is whether the lane had a herdr workspace when kitt last saw it:
	// what `kitt restore` opens again after herdr closed it with the repo's.
	Open bool `json:"open,omitempty"`
}

// DevStart is what an app's dev server was started with: the pane it runs in
// and a hash of its config, so a changed config restarts it.
type DevStart struct {
	Pane string    `json:"pane"`
	Hash string    `json:"hash"`
	At   time.Time `json:"at"`
}

type EmuState struct {
	Lane   string `json:"lane"`
	Port   int    `json:"port"`
	Device string `json:"device,omitempty"`
	// Platform and ID name the device itself, so a running proof stays on it.
	Platform string    `json:"platform,omitempty"`
	ID       string    `json:"id,omitempty"`
	At       time.Time `json:"at"`
}

type CheckResult struct {
	At     time.Time `json:"at"`
	Commit string    `json:"commit"`
	Tree   string    `json:"tree,omitempty"`
	Passed int       `json:"passed"`
	Failed []string  `json:"failed,omitempty"`
}

type ProofState struct {
	Dir    string `json:"dir"`
	Status string `json:"status"`
	Shots  int    `json:"shots"`
	Commit string `json:"commit"`
	Tree   string `json:"tree,omitempty"`
	Note   string `json:"note,omitempty"`
	// Journey is the [[journey]] kitt prove ran for this proof.
	Journey string    `json:"journey,omitempty"`
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitempty"`
	// Hosted is the stamp of a proof begun with --hosted: the hosted databases it ran against.
	Hosted []HostedUse `json:"hosted,omitempty"`
}

func statePath() string { return filepath.Join(configDir(), "state.json") }

func loadState() State {
	s, _ := readState()
	return s
}

// readState is the state, empty when there is no file yet. A file that is
// there and cannot be read is an error: it does not mean there are no lanes.
func readState() (State, error) {
	var s State
	err := readJSON(statePath(), &s)
	if os.IsNotExist(err) {
		err = nil
	}
	if s.Lanes == nil {
		s.Lanes = map[string]*LaneState{}
	}
	return s, err
}

// updateState reads, changes and writes the state under a lock, so two kitt
// processes (a dashboard and an agent's `kitt proof`) never lose each other's write.
func updateState(change func(*State)) error {
	return locked("state", func() error {
		s, err := readState()
		if err != nil {
			// Written back, an empty state would forget every lane.
			return fail("%s cannot be read, so nothing was changed: %v", statePath(), err)
		}
		change(&s)
		return writeJSON(statePath(), s)
	})
}

// locked runs fn while holding the named lock in kitt's folder: a directory,
// made in one step, so of two processes exactly one gets it. A lock older than
// ten seconds is left over from a crash and is taken.
func locked(name string, fn func() error) error {
	lock := filepath.Join(configDir(), name+".lock")
	_ = os.MkdirAll(configDir(), 0o755)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := os.Mkdir(lock, 0o755); err == nil {
			break
		}
		if info, err := os.Stat(lock); err == nil && time.Since(info.ModTime()) > 10*time.Second {
			_ = os.Remove(lock)
			continue
		}
		if time.Now().After(deadline) {
			return fail("kitt %s is locked by another process", name)
		}
		time.Sleep(40 * time.Millisecond)
	}
	defer os.Remove(lock)
	return fn()
}

// laneEntry is a lane's entry, made when it has none yet. The main checkout is
// a lane without an entry until something is kept for it (a check, a proof, a
// dev server); its entry has slot 0, which freeSlot never hands out, and
// lanesOf keeps it the main checkout, named by its base branch.
func (s *State) laneEntry(lane Lane) *LaneState {
	entry := s.Lanes[lane.key()]
	if entry == nil {
		entry = &LaneState{Repo: lane.Repo, Name: lane.Name, Path: lane.Path, Slot: lane.Slot, Created: time.Now()}
		s.Lanes[lane.key()] = entry
	}
	return entry
}

// freeSlot is the lowest slot above 0 no lane of the repo holds; slot 0 is the
// main checkout's.
func (s State) freeSlot(repo string) int {
	used := map[int]bool{}
	for _, lane := range s.Lanes {
		if lane.Repo == repo {
			used[lane.Slot] = true
		}
	}
	for slot := 1; ; slot++ {
		if !used[slot] {
			return slot
		}
	}
}
