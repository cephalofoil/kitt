package main

import (
	"strings"
	"testing"
)

func useChats(t *testing.T, list ...chat) {
	t.Helper()
	old := readChats
	readChats = func() ([]chat, error) { return list, nil }
	t.Cleanup(func() { readChats = old })
}

func TestChatsNameTheMainChatAndTheLanes(t *testing.T) {
	w := newLaneWorld(t)
	for _, name := range []string{"one", "two"} {
		if err := w.new(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(w.repo)
	one := w.lanePath("one")
	useChats(t, chat{"s1", "Old lead", w.repo, "idle"}, chat{"s2", "New lead", w.repo, "busy"}, chat{"s3", "Login", one, "busy"},
		chat{"s4", "Someone's own chat", w.repo, "idle"}, chat{"s5", "Elsewhere", w.root, "idle"})

	if out := printed(t, func() error { return cmdChats(nil) }); !strings.Contains(out, "none is running") || !strings.Contains(out, `lane one  "Login"  busy`) {
		t.Errorf("before there is a main chat:\n%s", out)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
	if out := printed(t, func() error { return cmdMain(nil) }); strings.Contains(out, "takes over") || !strings.Contains(out, `main chat  "Old lead"  this chat`) {
		t.Errorf("the first main chat:\n%s", out)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s2")
	if out := printed(t, func() error { return cmdMain(nil) }); !strings.Contains(out, `takes over from "Old lead"`) {
		t.Errorf("a second one takes over and says so:\n%s", out)
	}

	// Asked from a lane; the chat was renamed meanwhile.
	useChats(t, chat{"s2", "Lead, renamed", w.repo, "idle"}, chat{"s3", "Login", one, "busy"}, chat{"s4", "Someone's own chat", w.repo, "idle"})
	t.Chdir(one)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "s3")
	out := printed(t, func() error { return cmdChats(nil) })
	if out != "main chat  \"Lead, renamed\"  idle\nlane one  \"Login\"  this chat\n" {
		t.Errorf("from a lane:\n%s", out)
	}
	if err := cmdMain(nil); err == nil || !strings.Contains(err.Error(), "main checkout") {
		t.Errorf("a lane's chat is not the main one: %v", err)
	}

	// The main chat was closed.
	useChats(t, chat{"s3", "Login", one, "busy"})
	if out := printed(t, func() error { return cmdChats(nil) }); !strings.Contains(out, "none is running") {
		t.Errorf("a closed main chat is not named:\n%s", out)
	}
}

// The main chat is pinned when it takes the lead, not again each time it asks.
func TestMainPinsItselfOnce(t *testing.T) {
	w := newLaneWorld(t)
	t.Chdir(w.repo)
	useChats(t, chat{"s1", "Lead", w.repo, "idle"}, chat{"s2", "Next lead", w.repo, "idle"})
	pins, before := 0, pinOwnTerminal
	pinOwnTerminal = func() bool { pins++; return true }
	defer func() { pinOwnTerminal = before }()
	for _, step := range []struct {
		session string
		pins    int
	}{{"s1", 1}, {"s1", 1}, {"s2", 2}} {
		t.Setenv("CLAUDE_CODE_SESSION_ID", step.session)
		printed(t, func() error { return cmdMain(nil) })
		if pins != step.pins {
			t.Errorf("%s: pinned %d times, want %d", step.session, pins, step.pins)
		}
	}
}

func TestMainOutsideAChat(t *testing.T) {
	w := newLaneWorld(t)
	t.Chdir(w.repo)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	if err := cmdMain(nil); err == nil || !strings.Contains(err.Error(), "no Claude Code chat") {
		t.Errorf("%v", err)
	}
	if len(loadState().Main) != 0 {
		t.Error("nothing is kept")
	}
}
