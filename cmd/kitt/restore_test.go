package main

import (
	"reflect"
	"sort"
	"testing"
)

func TestOpenChanges(t *testing.T) {
	main := Lane{Name: "master", Path: "/r/app", IsMain: true, Managed: true}
	lane := func(name string, open bool) Lane {
		return Lane{Name: name, Path: "/r/lanes/" + name, Managed: true, State: &LaneState{Open: open}}
	}
	gallery, profile, fresh := lane("gallery", true), lane("profile", true), lane("fresh", false)
	lanes := []Lane{main, gallery, profile, fresh}
	ws := func(open ...Lane) map[string]string {
		m := map[string]string{}
		for i, l := range open {
			m[l.key()] = string(rune('a' + i))
		}
		return m
	}

	cases := []struct {
		name string
		open map[string]string
		want map[string]bool
	}{
		{"as remembered", ws(main, gallery, profile), map[string]bool{}},
		{"a lane closed by hand", ws(main, gallery), map[string]bool{profile.key(): false}},
		{"a lane opened", ws(main, gallery, profile, fresh), map[string]bool{fresh.key(): true}},
		// herdr closed the lanes with the repo's workspace: they are to come back.
		{"the repo closed", ws(), map[string]bool{}},
		{"a lane open without the repo", ws(fresh), map[string]bool{fresh.key(): true}},
	}
	for _, c := range cases {
		if got := openChanges(lanes, c.open, main.Path); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestOrphaned(t *testing.T) {
	main := Lane{Name: "master", Path: "/r/app", IsMain: true, Managed: true}
	gallery := Lane{Name: "gallery", Path: "/r/lanes/gallery", Managed: true, State: &LaneState{}}
	foreign := Lane{Name: "foreign", Path: "/r/other"}
	lanes := []Lane{main, gallery, foreign}

	if got := orphaned(lanes, map[string]string{gallery.key(): "s2"}); got == nil || got.Name != "master" {
		t.Errorf("a lane open without its repo: the repo is to open, got %v", got)
	}
	if got := orphaned(lanes, map[string]string{main.key(): "s1", gallery.key(): "s2"}); got != nil {
		t.Errorf("the repo open: nothing to do, got %v", got.Name)
	}
	if got := orphaned(lanes, map[string]string{}); got != nil {
		t.Errorf("nothing open: the repo stays closed, got %v", got.Name)
	}
	if got := orphaned(lanes, map[string]string{foreign.key(): "s3"}); got != nil {
		t.Errorf("a worktree that is no lane does not open the repo, got %v", got.Name)
	}
}

func TestToRestore(t *testing.T) {
	main := Lane{Name: "master", Path: "/r/app", IsMain: true, Managed: true}
	gallery := Lane{Name: "gallery", Path: "/r/lanes/gallery", Managed: true, State: &LaneState{Open: true}}
	closed := Lane{Name: "closed", Path: "/r/lanes/closed", Managed: true, State: &LaneState{}}
	foreign := Lane{Name: "foreign", Path: "/r/other"}
	lanes := []Lane{main, gallery, closed, foreign}
	names := func(ls []Lane) []string {
		var out []string
		for _, l := range ls {
			out = append(out, l.Name)
		}
		sort.Strings(out)
		return out
	}

	if got := names(toRestore(lanes, map[string]string{}, false)); !reflect.DeepEqual(got, []string{"gallery", "master"}) {
		t.Errorf("after the repo closed: %v", got)
	}
	if got := toRestore(lanes, map[string]string{}, false); got[0].Name != "master" {
		t.Errorf("the repo's own workspace is to open first, got %s", got[0].Name)
	}
	if got := names(toRestore(lanes, map[string]string{}, true)); !reflect.DeepEqual(got, []string{"closed", "gallery", "master"}) {
		t.Errorf("--all: %v", got)
	}
	open := map[string]string{main.key(): "w1", gallery.key(): "w2"}
	if got := toRestore(lanes, open, false); len(got) != 0 {
		t.Errorf("all open: %v", names(got))
	}
}
