package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFindIssue(t *testing.T) {
	lane := linkLane(t, linearToml, LaneState{Ticket: "ENG-12"})
	for arg, want := range map[string]string{
		"ENG-7": "ENG-7", "eng-7": "ENG-7", // the repo's own team
		"one": "ENG-12", "r/one": "ENG-12", // a lane, for its ticket
		"ops-3": "OPS-3", // another team's, when no lane has that name
	} {
		if _, _, id, err := findIssue(arg, "r"); err != nil || id != want {
			t.Errorf("findIssue(%q) = %q %v, want %q", arg, id, err, want)
		}
	}
	for arg, want := range map[string]string{"412": "a Linear id like ENG-123", "nothing": "no lane", "main": "has no ticket"} {
		if _, _, _, err := findIssue(arg, "r"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("findIssue(%q): %v, want %q", arg, err, want)
		}
	}
	inDir(t, lane.Path)
	if _, dir, id, err := findIssue("", ""); err != nil || id != "ENG-12" || dir != lane.Path {
		t.Errorf("nothing is the lane it runs in: %q %q %v", id, dir, err)
	}
	if _, _, _, err := findIssue("", "r"); err == nil || !strings.Contains(err.Error(), "name the issue") {
		t.Errorf("--repo alone: %v", err)
	}

	// A pull request's lane: its branch names the ticket.
	_ = updateState(func(s *State) { s.Lanes[lane.key()].Ticket = "" })
	git(t, lane.Path, "branch", "-m", "tom/eng-14-logout")
	if _, _, id, err := findIssue("", ""); err != nil || id != "ENG-14" {
		t.Errorf("the branch's ticket: %q %v", id, err)
	}
}

func TestFindIssueOnGitHub(t *testing.T) {
	lane := linkLane(t, "", LaneState{Issue: 412})
	for arg, want := range map[string]string{"7": "7", "#7": "7", "one": "412"} {
		if _, _, id, err := findIssue(arg, "r"); err != nil || id != want {
			t.Errorf("findIssue(%q) = %q %v, want %q", arg, id, err, want)
		}
	}
	if _, _, _, err := findIssue("ENG-7", "r"); err == nil || !strings.Contains(err.Error(), "a GitHub issue like #412") {
		t.Errorf("a ticket in a GitHub repo: %v", err)
	}

	// A lane from before the repo moved to Linear: its number is nothing Linear knows.
	writeToml(t, lane.Path, linearToml)
	if _, _, _, err := findIssue("one", ""); err == nil || !strings.Contains(err.Error(), "not in r's tracker") {
		t.Errorf("another tracker's issue: %v", err)
	}
}

func TestReadIssue(t *testing.T) {
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	ed := &editorTracker{
		fakeTracker: fakeTracker{issues: map[string]Issue{"ENG-5": {Ticket: "ENG-5", Title: "Empty \x1b[31mstate", State: "In Review",
			URL: "https://linear.app/x/issue/ENG-5", Labels: []string{"web"}, Body: "Show a hint.<!-- template -->\n\n- [ ] hint"}}},
		thread: []trackerComment{
			{Author: "ana", Created: at, Body: "Also on the phone."},
			{Author: "tom", Created: at.Add(time.Hour), Body: "**Proof sheet v2: pass**\n\nThe hint shows."},
		},
	}
	old := trackerFor
	trackerFor = func(RepoConfig, string) (tracker, error) { return ed, nil }
	t.Cleanup(func() { trackerFor = old })

	view, err := readIssue(RepoConfig{Tracker: TrackerCfg{Kind: "linear", Team: "ENG"}}, "", "ENG-5")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writeIssue(&out, view)
	text := out.String()
	last := -1
	for _, want := range []string{"ENG-5  Empty state\n", "state   In Review\n", "labels  web\n", "url     https://linear.app/x/issue/ENG-5\n",
		"Show a hint.", "- [ ] hint", "comment 1 of 2 · ana", "Also on the phone.", "comment 2 of 2 · tom", "a proof kitt posted", "The hint shows."} {
		at := strings.Index(text, want)
		if at <= last {
			t.Errorf("%q is missing or out of order in:\n%s", want, text)
		}
		last = at
	}
	if strings.Contains(text, "\x1b") || strings.Contains(text, "template") {
		t.Errorf("escape sequences and hidden comments stay out:\n%q", text)
	}

	var got map[string]any
	data, _ := json.Marshal(view)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	comments := got["comments"].([]any)
	if got["id"] != "ENG-5" || got["on"] != "linear" || len(comments) != 2 || comments[0].(map[string]any)["proof"] != false || comments[1].(map[string]any)["proof"] != true {
		t.Errorf("--json: %s", data)
	}
}

func TestLinearCommentsInOrder(t *testing.T) {
	calls, _ := linearServer(t,
		`{"data":{"issue":{"comments":{"nodes":[`+
			`{"id":"c-3","body":"third","createdAt":"2026-12-03T00:00:00Z","user":{"isMe":true,"displayName":"tom"}},`+
			`{"id":"c-2","body":"second","createdAt":"2026-12-02T00:00:00Z","user":null,"botActor":{"name":"GitHub"},"externalUser":null}],`+
			`"pageInfo":{"hasNextPage":true,"endCursor":"next"}}}}}`,
		`{"data":{"issue":{"comments":{"nodes":[{"id":"c-1","body":"first","createdAt":"2026-12-01T00:00:00Z","user":{"isMe":false,"displayName":"ana"}}],`+
			`"pageInfo":{"hasNextPage":false,"endCursor":"end"}}}}}`,
	)
	list, err := newLinear(sentinelKey, "ENG").comments("ENG-1")
	if err != nil || len(list) != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	var got []string
	for _, c := range list {
		got = append(got, c.Author+": "+c.Body)
	}
	if strings.Join(got, ", ") != "ana: first, GitHub: second, tom: third" || !list[2].Mine {
		t.Errorf("newest last: %v", got)
	}
	if (*calls)[0].Variables["after"] != nil || (*calls)[1].Variables["after"] != "next" {
		t.Errorf("the second page: %v %v", (*calls)[0].Variables, (*calls)[1].Variables)
	}
}

func TestGitHubIssueWithComments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	dir := t.TempDir()
	script := `#!/bin/sh
case "$*" in
*"--json comments"*) echo '{"comments":[{"id":"a","body":"one","viewerDidAuthor":false,"createdAt":"2026-12-01T00:00:00Z","author":{"login":"ana"}},{"id":"b","body":"**Proof pass**","viewerDidAuthor":true,"createdAt":"2026-12-02T00:00:00Z","author":{"login":"tom"}}]}' ;;
*) echo '{"number":412,"title":"Checkout","body":"Pay","url":"https://github.com/a/b/issues/412","state":"OPEN","labels":[]}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	view, err := readIssue(RepoConfig{Tracker: TrackerCfg{Kind: "github"}}, dir, "412")
	if err != nil {
		t.Fatal(err)
	}
	if view.ID != "#412" || view.On != "github" || view.State != "open" || view.Description != "Pay" || len(view.Comments) != 2 ||
		view.Comments[0].Author != "ana" || view.Comments[0].Proof || !view.Comments[1].Proof {
		t.Errorf("%+v", view)
	}
}
