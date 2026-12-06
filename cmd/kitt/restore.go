package main

import (
	"fmt"
	"strings"
)

// A repo's lanes sit under its main checkout's workspace in herdr. The TUI
// closes them with it: closing the last tab of the repo's workspace takes every
// lane's workspace along. kitt remembers which lanes were open, so `kitt
// restore` (w in the dashboard) opens them again, under the repo's workspace.
// The herdr app keeps the lanes, outside the repo: there the dashboard opens
// the repo's workspace again by itself.

// openChanges is which lanes' open mark changes by what herdr shows now, by
// lane key. A lane closed while the repo's workspace is closed too says
// nothing: herdr closed it with the repo's, and it is to come back.
func openChanges(lanes []Lane, open map[string]string, repoPath string) map[string]bool {
	repoOpen := open[norm(repoPath)] != ""
	changes := map[string]bool{}
	for _, lane := range lanes {
		if lane.IsMain || lane.State == nil {
			continue
		}
		now := open[lane.key()] != ""
		if now == lane.State.Open || (!now && !repoOpen) {
			continue
		}
		changes[lane.key()] = now
	}
	return changes
}

// noteOpen keeps the lanes' open marks.
func noteOpen(changes map[string]bool) {
	if len(changes) == 0 {
		return
	}
	_ = updateState(func(s *State) {
		for key, open := range changes {
			if kept := s.Lanes[key]; kept != nil {
				kept.Open = open
			}
		}
	})
}

// orphaned is the repo's main checkout when its workspace is closed while a
// lane of it is open: the herdr app keeps such a lane, outside the repo it
// belongs under, so kitt opens the repo's workspace again.
func orphaned(lanes []Lane, open map[string]string) *Lane {
	var main *Lane
	lane := false
	for i := range lanes {
		switch {
		case lanes[i].IsMain:
			main = &lanes[i]
		case lanes[i].Managed && open[lanes[i].key()] != "":
			lane = true
		}
	}
	if main == nil || !lane || open[main.key()] != "" {
		return nil
	}
	return main
}

// toRestore is what a restore opens, in order: the repo's own checkout first,
// so herdr nests the lanes under it, then each lane that was open (all: every
// lane kitt keeps). What is open already is left as it is.
func toRestore(lanes []Lane, open map[string]string, all bool) []Lane {
	var out []Lane
	for _, lane := range lanes {
		if !lane.Managed || open[lane.key()] != "" {
			continue
		}
		if lane.IsMain || all || (lane.State != nil && lane.State.Open) {
			out = append(out, lane)
		}
	}
	return out
}

// restoreRepo opens the repo's workspace and its lanes that were open, and
// says which it opened.
func restoreRepo(repo RepoRef, all bool) ([]string, error) {
	if !hasHerdr() {
		return nil, fail("herdr is not running")
	}
	var opened []string
	for _, lane := range toRestore(lanesOf(repo, loadState()), herdrWorkspaceOf(repo.Path), all) {
		if _, err := herdrOpen(lane, false); err != nil {
			return opened, fail("%s: %v", lane.Name, err)
		}
		if lane.IsMain {
			opened = append(opened, repo.Name)
		} else {
			opened = append(opened, lane.Name)
		}
	}
	return opened, nil
}

// cmdRestore opens a repo in herdr again as it was: its own workspace, and
// under it the lanes that were open.
func cmdRestore(args []string) error {
	rest, opts := flags(args, "all")
	name := opts["repo"]
	if name == "" && len(rest) > 0 {
		name = rest[0]
	}
	repo, err := findRepo(name)
	if err != nil {
		return err
	}
	opened, err := restoreRepo(repo, opts["all"] != "")
	switch {
	case err != nil:
		return err
	case len(opened) == 0:
		fmt.Printf("%s is open in %s as it was\n", repo.Name, herdrName())
	default:
		fmt.Printf("%s: opened %s\n", repo.Name, strings.Join(opened, ", "))
	}
	return nil
}
