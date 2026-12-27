package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// On Windows a file that is just being replaced cannot be opened for a moment,
// and an open one cannot be replaced. Neither may look like "no lanes".
func TestStateIsReadWhileItIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	full := State{Lanes: map[string]*LaneState{}}
	for i := range 40 {
		name := fmt.Sprint("lane-", i)
		full.Lanes["r/"+name] = &LaneState{Repo: "r", Name: name}
	}
	if err := writeJSON(path, full); err != nil {
		t.Fatal(err)
	}
	stop, wrote := time.Now().Add(1500*time.Millisecond), make(chan error, 1)
	go func() {
		var first error
		for time.Now().Before(stop) {
			if err := writeJSON(path, full); err != nil && first == nil {
				first = err
			}
			time.Sleep(time.Millisecond)
		}
		wrote <- first
	}()
	bad, reads := 0, 0
	for ; time.Now().Before(stop); reads++ {
		var s State
		if err := readJSON(path, &s); err != nil || len(s.Lanes) != 40 {
			if bad == 0 {
				t.Logf("first: %v, %d lanes", err, len(s.Lanes))
			}
			bad++
		}
	}
	if err := <-wrote; err != nil {
		t.Errorf("a write failed: %v", err)
	}
	if bad > 0 {
		t.Errorf("%d of %d reads failed", bad, reads)
	}
}

func TestAStateThatCannotBeReadIsNotOverwritten(t *testing.T) {
	linkLane(t, linearToml, LaneState{})
	broken := []byte(`{"lanes": {"r/one": `)
	if err := os.WriteFile(statePath(), broken, 0o644); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := updateState(func(*State) { called = true }); err == nil || called {
		t.Errorf("err %v, called %v", err, called)
	}
	if got, _ := os.ReadFile(statePath()); string(got) != string(broken) {
		t.Errorf("the file was replaced: %s", got)
	}
	_ = os.Remove(statePath())
	if err := updateState(func(*State) {}); err != nil {
		t.Errorf("no file yet is an empty state: %v", err)
	}
}
